"""Local TTS sidecar (Piper voices through sherpa-onnx) for bin-tts-manager.

  GET  /healthz
       200 {"status":"ok","voices":["en_US-ljspeech-medium","es_MX-claude-high"]}
  POST /v1/synthesize   JSON {"text": "...", "language": "en-US", "voice": ""}
       200 raw PCM16 little endian mono 16 kHz,
           Content-Type: application/octet-stream, X-Sample-Rate: 16000
       400 empty text, unsupported language, voice that is not installed
       503 no synthesis slot free within 5 s (LOCAL_TTS_MAX_CONCURRENCY)

Piper output (22.05 kHz) is resampled to 16 kHz with
scipy.signal.resample_poly(up=320, down=441). The result is scaled down only
when its peak would exceed full scale (no clipping, no gain up).

Thread safety of the sherpa-onnx engine (sherpa-onnx v1.13.8 source, checked):
the espeak-ng phonemizer call is guarded by a process wide mutex
(piper-phonemize-lexicon.cc, CallPhonemizeEspeak) and espeak-ng is initialised
once per process (std::call_once); the VITS model run uses an ONNX Runtime
session whose Run() is thread safe and keeps no per call state in the object.
So one engine per voice is shared by the synthesis threads.

Logging: voice, language, text length, durations and status only. Never the
text or the audio.
"""

import json
import logging
import math
import os
import threading
import time
from http import HTTPStatus
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from typing import Callable, Dict, List, Optional, Tuple

import numpy as np
from scipy.signal import resample_poly

log = logging.getLogger("localtts")

OUTPUT_SAMPLE_RATE = 16000
SUPPORTED_LANGUAGES = ("en", "es")
MAX_TEXT_CHARS = 5000
MAX_BODY_BYTES = 1 << 20
SLOT_WAIT_SECONDS = 5.0


class HttpError(Exception):
    def __init__(self, status: int, message: str):
        super().__init__(message)
        self.status = status
        self.message = message


def base_language(value: str) -> str:
    value = (value or "").strip().lower()
    for sep in ("-", "_"):
        value = value.split(sep, 1)[0]
    return value


def resample_ratio(sample_rate: int) -> Tuple[int, int]:
    g = math.gcd(OUTPUT_SAMPLE_RATE, sample_rate)
    return OUTPUT_SAMPLE_RATE // g, sample_rate // g


def to_pcm16_16k(samples, sample_rate: int) -> bytes:
    """Float samples in [-1, 1] at sample_rate to PCM16 little endian at 16 kHz."""
    x = np.asarray(samples, dtype=np.float32)
    if x.size == 0:
        raise ValueError("empty audio")
    if sample_rate != OUTPUT_SAMPLE_RATE:
        up, down = resample_ratio(sample_rate)  # 22050 gives 320 and 441
        x = resample_poly(x, up, down).astype(np.float32)
    peak = float(np.max(np.abs(x)))
    if peak > 1.0:
        x = x / peak  # scale down instead of clipping
    return np.rint(x * 32767.0).astype("<i2").tobytes()


def make_sherpa_engine(voice_dir: str, name: str, threads: int):
    import sherpa_onnx  # imported late: tests run without it

    cfg = sherpa_onnx.OfflineTtsConfig(
        model=sherpa_onnx.OfflineTtsModelConfig(
            vits=sherpa_onnx.OfflineTtsVitsModelConfig(
                model=os.path.join(voice_dir, f"{name}.onnx"),
                tokens=os.path.join(voice_dir, "tokens.txt"),
                data_dir=os.path.join(voice_dir, "espeak-ng-data"),
            ),
            num_threads=threads,
            provider="cpu",
        )
    )
    return sherpa_onnx.OfflineTts(cfg)


class TtsApp:
    def __init__(
        self,
        voices_dir: str,
        voice_en: str = "en_US-ljspeech-medium",
        voice_es: str = "es_MX-claude-high",
        threads: int = 1,
        max_concurrency: int = 2,
        engine_factory: Callable[[str, str, int], object] = make_sherpa_engine,
        slot_wait: float = SLOT_WAIT_SECONDS,
    ):
        self.voices_dir = voices_dir
        self.default_voice = {"en": voice_en, "es": voice_es}
        self.threads = threads
        self._factory = engine_factory
        self._slots = threading.BoundedSemaphore(max_concurrency)
        self._slot_wait = slot_wait
        self._engines: Dict[str, object] = {}
        self._engine_lock = threading.Lock()

    def installed_voices(self) -> List[str]:
        names = []
        try:
            entries = sorted(os.listdir(self.voices_dir))
        except OSError:
            return names
        for name in entries:
            d = os.path.join(self.voices_dir, name)
            if os.path.isfile(os.path.join(d, f"{name}.onnx")) and os.path.isfile(
                os.path.join(d, "tokens.txt")
            ):
                names.append(name)
        return names

    def preload(self) -> None:
        installed = self.installed_voices()
        for lang, voice in self.default_voice.items():
            if voice not in installed:
                raise RuntimeError(f"default voice for {lang} is not installed: {voice}")
            self._engine(voice)

    def _engine(self, voice: str):
        with self._engine_lock:
            eng = self._engines.get(voice)
            if eng is None:
                started = time.monotonic()
                eng = self._factory(os.path.join(self.voices_dir, voice), voice, self.threads)
                self._engines[voice] = eng
                log.info("voice loaded voice=%s seconds=%.1f", voice, time.monotonic() - started)
            return eng

    def healthz(self) -> dict:
        return {"status": "ok", "voices": self.installed_voices()}

    def resolve(self, req: dict) -> Tuple[str, str, str]:
        """Validate a request body. Returns (text, voice, language)."""
        if not isinstance(req, dict):
            raise HttpError(400, "body must be a JSON object")
        text = req.get("text")
        if not isinstance(text, str) or not text.strip():
            raise HttpError(400, "text is empty")
        if len(text) > MAX_TEXT_CHARS:
            raise HttpError(413, "text is too long")
        language = req.get("language") or ""
        voice = req.get("voice") or ""
        if not isinstance(language, str) or not isinstance(voice, str):
            raise HttpError(400, "language and voice must be strings")
        lang = base_language(language)
        if language and lang not in SUPPORTED_LANGUAGES:
            raise HttpError(400, "unsupported language")
        if voice:
            if voice not in self.installed_voices():  # never joined into a path unchecked
                raise HttpError(400, "voice is not installed")
        elif lang:
            voice = self.default_voice[lang]
        else:
            raise HttpError(400, "language or voice is required")
        return text, voice, lang

    def synthesize(self, req: dict) -> Tuple[bytes, dict]:
        text, voice, lang = self.resolve(req)
        if not self._slots.acquire(timeout=self._slot_wait):
            raise HttpError(503, "all synthesis slots are busy")
        started = time.monotonic()
        try:
            engine = self._engine(voice)
            try:
                audio = engine.generate(text, sid=0, speed=1.0)
                pcm = to_pcm16_16k(audio.samples, int(audio.sample_rate))
            except ValueError:
                log.error("synthesis returned no audio voice=%s language=%s", voice, lang)
                raise HttpError(500, "synthesis returned no audio")
            except HttpError:
                raise
            except Exception as exc:  # pylint: disable=broad-except
                log.error("synthesis failed voice=%s language=%s error=%s", voice, lang, type(exc).__name__)
                raise HttpError(500, "synthesis failed")
        finally:
            self._slots.release()
        wall = time.monotonic() - started
        log.info(
            "synthesized voice=%s language=%s chars=%d audio_seconds=%.2f wall=%.2fs",
            voice, lang, len(text), len(pcm) / 2 / OUTPUT_SAMPLE_RATE, wall,
        )
        return pcm, {"voice": voice, "language": lang}


def make_handler(app: TtsApp):
    class Handler(BaseHTTPRequestHandler):
        protocol_version = "HTTP/1.1"
        server_version = "localtts"
        timeout = 30  # a stalled client must not hold a thread forever

        def log_message(self, fmt, *args):  # no client address or path in logs
            pass

        def _send(self, status: int, body: bytes, content_type: str, extra: Optional[dict] = None):
            self.send_response(status)
            self.send_header("Content-Type", content_type)
            self.send_header("Content-Length", str(len(body)))
            for k, v in (extra or {}).items():
                self.send_header(k, v)
            self.end_headers()
            self.wfile.write(body)

        def _json(self, status: int, obj: dict, extra: Optional[dict] = None):
            self._send(status, (json.dumps(obj) + "\n").encode(), "application/json", extra)

        def do_GET(self):  # noqa: N802
            if self.path == "/healthz":
                self._json(200, app.healthz())
            else:
                self._json(404, {"error": "not found"})

        def do_POST(self):  # noqa: N802
            if self.path != "/v1/synthesize":
                self._json(404, {"error": "not found"})
                return
            try:
                try:
                    length = int(self.headers.get("Content-Length", ""))
                except ValueError:
                    raise HttpError(411, "Content-Length is required")
                if length < 0 or length > MAX_BODY_BYTES:
                    raise HttpError(413, "body is too large")
                raw = self.rfile.read(length)
                try:
                    req = json.loads(raw)
                except (ValueError, RecursionError):
                    raise HttpError(400, "body is not valid JSON")
                pcm, _ = app.synthesize(req)
            except HttpError as err:
                if err.status in (411, 413):
                    self.close_connection = True  # the body was not read
                extra = {"Retry-After": "1"} if err.status == 503 else None
                self._json(err.status, {"error": err.message}, extra)
                return
            self._send(
                200, pcm, "application/octet-stream", {"X-Sample-Rate": str(OUTPUT_SAMPLE_RATE)}
            )

    return Handler


def make_server(app: TtsApp, host: str, port: int) -> ThreadingHTTPServer:
    srv = ThreadingHTTPServer((host, port), make_handler(app))
    srv.daemon_threads = True
    return srv


def load_app(env=None) -> Tuple[TtsApp, int]:
    env = os.environ if env is None else env
    threads = int(env.get("LOCAL_TTS_THREADS", "1"))
    conc = int(env.get("LOCAL_TTS_MAX_CONCURRENCY", "2"))
    if threads < 1 or conc < 1:
        raise ValueError("LOCAL_TTS_THREADS and LOCAL_TTS_MAX_CONCURRENCY must be >= 1")
    app = TtsApp(
        voices_dir=env.get("LOCAL_TTS_VOICES_DIR", "/opt/voices"),
        voice_en=env.get("LOCAL_TTS_VOICE_EN", "en_US-ljspeech-medium"),
        voice_es=env.get("LOCAL_TTS_VOICE_ES", "es_MX-claude-high"),
        threads=threads,
        max_concurrency=conc,
    )
    return app, int(env.get("LISTEN_PORT", env.get("PORT", "8080")))


def main() -> None:
    import signal

    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(name)s %(message)s")
    app, port = load_app()
    app.preload()
    server = make_server(app, "0.0.0.0", port)
    signal.signal(signal.SIGTERM, lambda *_: threading.Thread(target=server.shutdown).start())
    log.info("listening port=%d voices=%s", port, ",".join(app.installed_voices()))
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        pass
    finally:
        server.server_close()


if __name__ == "__main__":
    main()
