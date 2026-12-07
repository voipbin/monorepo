"""Local STT sidecar (Moonshine streaming) for bin-transcribe-manager.

Protocol (one port, default 8080):

  GET /healthz
      200 {"status":"ok","languages":["en","es"],"free_slots":N}

  WebSocket /v1/stream?language=<en|es>
      Refused before the upgrade with HTTP 400 (language missing, not en/es,
      or not served by this instance) or HTTP 503 (LOCAL_STT_MAX_STREAMS
      reached). After the upgrade the server starts a model stream and sends
      {"type":"ready"}. The client sends binary frames (slin 8 kHz mono
      16 bit little endian, 320 bytes per 20 ms). The server sends text
      messages {"type":"interim"|"final","text":"..."}.

      Progress: about once per second of audio that the model has processed
      (the model call has returned), the server sends {"type":"progress",
      "text":""}, whether or not there is any text. It is not a result: it is
      never a final and it carries no text. The client uses it as the sign that
      the model is alive while the audio is not a speech (a tone, music, a
      noise), for which the model sends nothing. When the model hangs the
      progress stops.

      Optional client text message {"type":"end"}: the server processes the
      queued audio, flushes the open lines as finals, then closes with 1000.
      A plain close of the connection does the same flush, but the finals can
      no longer be delivered.

Result contract (docs/plans/2026-12-08-VOIP-1762 design, section 2.4 item 3):
  (a) an interim is sent only for non-empty text, on LineTextChanged;
  (b) every LineCompleted of a line that had text sends one final; a completed
      line with empty text that had an interim sends the last interim text;
  (c) a line that never had text sends no final;
  (d) at a session end the open lines are flushed as finals of their last text;
  idle final: a line whose text did not change for LOCAL_STT_FINAL_AFTER
  seconds and that has no LineCompleted is finalized with its last text. The
  later LineCompleted of that line is suppressed only when its text equals the
  text already sent as final. A text change after an idle final is a new
  interim, and the LineCompleted sends a final again. After an idle final the
  later interims and finals carry only the text after the part already sent
  when the new line text extends it.

Logging: session id, language, duration and error class only. Never text or
audio.
"""

import asyncio
import collections
import concurrent.futures
import json
import logging
import os
import queue
import signal
import threading
import time
import uuid
from dataclasses import dataclass
from http import HTTPStatus
from typing import Callable, Dict, List, Optional
from urllib.parse import parse_qs, urlsplit

import numpy as np

log = logging.getLogger("localstt")

SUPPORTED_LANGUAGES = ("en", "es")
INPUT_SAMPLE_RATE = 8000
UPDATE_INTERVAL = 0.1
# Frames queued for a stream worker. 20 ms per frame, so 1500 is 30 s of audio.
MAX_QUEUED_FRAMES = 1500
MAX_MESSAGE_SIZE = 1 << 16


@dataclass
class Config:
    languages: List[str]
    max_streams: int = 4
    final_after: float = 3.0
    port: int = 8080
    host: str = "0.0.0.0"
    model_dir: str = "/opt/models"


def load_config(env=None) -> Config:
    env = os.environ if env is None else env
    langs = []
    for part in env.get("LOCAL_STT_LANGUAGES", "en,es").split(","):
        part = part.strip().lower()
        if not part:
            continue
        if part not in SUPPORTED_LANGUAGES:
            raise ValueError(f"unsupported LOCAL_STT_LANGUAGES entry: {part!r}")
        if part not in langs:
            langs.append(part)
    if not langs:
        raise ValueError("LOCAL_STT_LANGUAGES is empty")
    max_streams = int(env.get("LOCAL_STT_MAX_STREAMS", "4"))
    if max_streams < 1:
        raise ValueError("LOCAL_STT_MAX_STREAMS must be >= 1")
    final_after = float(env.get("LOCAL_STT_FINAL_AFTER", "3"))
    if final_after <= 0:
        raise ValueError("LOCAL_STT_FINAL_AFTER must be > 0")
    return Config(
        languages=langs,
        max_streams=max_streams,
        final_after=final_after,
        port=int(env.get("LISTEN_PORT", env.get("PORT", "8080"))),
        model_dir=env.get("LOCAL_STT_MODEL_DIR", "/opt/models"),
    )


def base_language(value: str) -> str:
    """Lower case base language: 'en-US' and 'en_us' give 'en'."""
    value = (value or "").strip().lower()
    for sep in ("-", "_"):
        value = value.split(sep, 1)[0]
    return value


class _Line:
    __slots__ = ("last_text", "interim_sent", "sent_final", "changed_at")

    def __init__(self, now: float):
        self.last_text = ""
        self.interim_sent = False
        self.sent_final = ""
        self.changed_at = now


class LineTracker:
    """Turns Moonshine line events into interim and final messages.

    Thread safe: events arrive on a stream worker thread, tick() on the event
    loop thread. emit(kind, text) is called with the lock held and must not
    block.
    """

    def __init__(
        self,
        emit: Callable[[str, str], None],
        final_after: float,
        clock: Callable[[], float] = time.monotonic,
    ):
        self._emit = emit
        self._final_after = final_after
        self._clock = clock
        self._lock = threading.Lock()
        self._lines: Dict[int, _Line] = {}
        self._done = collections.deque(maxlen=16)

    @staticmethod
    def _tail(sent_final: str, text: str) -> str:
        """The part of text that was not sent as final yet.

        When the text extends what was already sent, only the extension is
        returned, so the earlier part is not delivered twice. When the text
        was revised, the full text is returned.
        """
        if sent_final and text.startswith(sent_final):
            return text[len(sent_final):].strip()
        return text

    def on_text_changed(self, line_id: int, text: str) -> None:
        text = (text or "").strip()
        if not text:
            return
        with self._lock:
            if line_id in self._done:
                return
            st = self._lines.get(line_id)
            if st is None:
                st = self._lines[line_id] = _Line(self._clock())
            if text == st.last_text:
                return
            st.last_text = text
            st.changed_at = self._clock()
            payload = self._tail(st.sent_final, text)
            if payload:
                st.interim_sent = True
                self._emit("interim", payload)

    def on_completed(self, line_id: int, text: str) -> None:
        text = (text or "").strip()
        with self._lock:
            st = self._lines.pop(line_id, None)
            self._done.append(line_id)
            effective = text
            if not effective and st is not None and st.interim_sent:
                effective = st.last_text
            if not effective:
                return
            sent_final = st.sent_final if st is not None else ""
            if effective == sent_final:
                return
            payload = self._tail(sent_final, effective)
            if payload:
                self._emit("final", payload)

    def tick(self, now: Optional[float] = None) -> None:
        """Idle final for lines whose text stopped changing."""
        with self._lock:
            now = self._clock() if now is None else now
            for st in self._lines.values():
                if not st.last_text or st.last_text == st.sent_final:
                    continue
                if now - st.changed_at < self._final_after:
                    continue
                payload = self._tail(st.sent_final, st.last_text)
                st.sent_final = st.last_text
                if payload:
                    self._emit("final", payload)

    def flush(self) -> None:
        """Final for every open line with unsent text, then forget the lines."""
        with self._lock:
            for st in self._lines.values():
                if st.last_text and st.last_text != st.sent_final:
                    payload = self._tail(st.sent_final, st.last_text)
                    if payload:
                        self._emit("final", payload)
            self._lines.clear()

    def open_lines(self) -> int:
        with self._lock:
            return len(self._lines)


class Session:
    """One model stream plus its line tracker. Blocking; run on a worker thread."""

    def __init__(self, transcriber, tracker: LineTracker, on_progress: Optional[Callable[[], None]] = None):
        self._tracker = tracker
        self._on_progress = on_progress
        self._fed = 0  # samples that the model has taken
        self._reported = 0  # samples up to the last progress
        self._pending = b""
        self._stream = transcriber.create_stream(update_interval=UPDATE_INTERVAL)
        self._stream.add_listener(self._on_event)
        self._stream.start()
        self._closed = False

    def _on_event(self, event) -> None:
        # Matched by class name so this module does not import moonshine_voice
        # (tests run without it).
        kind = type(event).__name__
        if kind == "LineTextChanged":
            self._tracker.on_text_changed(event.line.line_id, event.line.text)
        elif kind == "LineCompleted":
            self._tracker.on_completed(event.line.line_id, event.line.text)
        elif kind == "Error":
            log.warning("model error class=%s", type(event.error).__name__)

    def feed(self, pcm: bytes) -> None:
        data = self._pending + pcm
        usable = len(data) - (len(data) % 2)
        self._pending = data[usable:]
        if not usable:
            return
        samples = np.frombuffer(data[:usable], dtype="<i2").astype(np.float32) / 32768.0
        # sample_rate=8000 is passed through; Moonshine resamples internally.
        self._stream.add_audio(samples.tolist(), INPUT_SAMPLE_RATE)
        # add_audio runs the model pass in the calling thread, so reaching this
        # line means the model took the audio and answered.
        self._fed += len(samples)
        if self._on_progress is not None and self._fed - self._reported >= INPUT_SAMPLE_RATE:
            self._reported = self._fed - (self._fed % INPUT_SAMPLE_RATE)
            self._on_progress()

    def finish(self) -> None:
        if self._closed:
            return
        self._closed = True
        try:
            self._stream.stop()
        except Exception as exc:  # pylint: disable=broad-except
            log.warning("stream stop failed class=%s", type(exc).__name__)
        self._tracker.flush()
        try:
            self._stream.close()
        except Exception as exc:  # pylint: disable=broad-except
            log.warning("stream close failed class=%s", type(exc).__name__)


def _worker(session: Session, frames: "queue.Queue", abort: threading.Event) -> Optional[str]:
    """Feed queued frames to the session until the None sentinel. Returns an
    error class name or None."""
    err = None
    try:
        while True:
            try:
                item = frames.get(timeout=0.5)
            except queue.Empty:
                if abort.is_set():
                    break
                continue
            if item is None or abort.is_set():
                break
            session.feed(item)
    except Exception as exc:  # pylint: disable=broad-except
        err = type(exc).__name__
    finally:
        session.finish()
    return err


class SttServer:
    def __init__(
        self,
        transcribers: Dict[str, object],
        config: Config,
        clock: Callable[[], float] = time.monotonic,
        on_session_end: Optional[Callable[[dict], None]] = None,
    ):
        self.transcribers = transcribers
        self.cfg = config
        self._clock = clock
        self._on_session_end = on_session_end
        self._active = 0
        self._pool = concurrent.futures.ThreadPoolExecutor(
            max_workers=config.max_streams + 1, thread_name_prefix="stt"
        )

    @property
    def languages(self) -> List[str]:
        return [l for l in self.cfg.languages if l in self.transcribers]

    @property
    def free_slots(self) -> int:
        return max(0, self.cfg.max_streams - self._active)

    # HTTP part, before the upgrade.
    def process_request(self, connection, request):
        parts = urlsplit(request.path)
        if parts.path == "/healthz":
            body = json.dumps(
                {"status": "ok", "languages": self.languages, "free_slots": self.free_slots}
            )
            resp = connection.respond(HTTPStatus.OK, body + "\n")
            del resp.headers["Content-Type"]  # headers are multi-valued
            resp.headers["Content-Type"] = "application/json"
            return resp
        if parts.path != "/v1/stream":
            return connection.respond(HTTPStatus.NOT_FOUND, "not found\n")
        lang = base_language((parse_qs(parts.query).get("language") or [""])[0])
        if lang not in SUPPORTED_LANGUAGES or lang not in self.transcribers:
            return connection.respond(HTTPStatus.BAD_REQUEST, "unsupported language\n")
        if self.free_slots < 1:
            return connection.respond(HTTPStatus.SERVICE_UNAVAILABLE, "stream limit reached\n")
        return None

    async def handler(self, ws) -> None:
        loop = asyncio.get_running_loop()
        parts = urlsplit(ws.request.path)
        lang = base_language((parse_qs(parts.query).get("language") or [""])[0])
        sid = uuid.uuid4().hex[:8]
        started = self._clock()
        # No await between the check and the reservation, so the slot count is
        # exact. A client that passed process_request but lost the race here is
        # closed and treated as a start failure by the caller (no ready).
        if self.free_slots < 1 or lang not in self.transcribers:
            await ws.close(1013, "stream limit reached")
            return
        self._active += 1
        err_class = None
        flushed: List[dict] = []
        out: asyncio.Queue = asyncio.Queue()
        end_requested = False

        def emit(kind: str, text: str) -> None:
            msg = json.dumps({"type": kind, "text": text}, ensure_ascii=False)
            if kind == "final":
                flushed.append({"text": text})
            loop.call_soon_threadsafe(out.put_nowait, msg)

        tracker = LineTracker(emit, self.cfg.final_after, self._clock)
        frames: "queue.Queue" = queue.Queue(maxsize=MAX_QUEUED_FRAMES)
        abort = threading.Event()
        worker_fut = None
        sender = None
        ticker = None
        try:
            try:
                session = await loop.run_in_executor(
                    self._pool, Session, self.transcribers[lang], tracker,
                    lambda: emit("progress", ""),
                )
            except Exception as exc:  # pylint: disable=broad-except
                err_class = type(exc).__name__
                await ws.close(1011, "stream start failed")
                return
            worker_fut = loop.run_in_executor(self._pool, _worker, session, frames, abort)

            def worker_done(fut):
                if fut.cancelled() or fut.exception() is not None or fut.result() is not None:
                    loop.create_task(ws.close(1011, "stream failed"))

            worker_fut.add_done_callback(worker_done)

            async def send_loop():
                while True:
                    msg = await out.get()
                    if msg is None:
                        return
                    try:
                        await ws.send(msg)
                    except Exception:  # pylint: disable=broad-except
                        return

            async def tick_loop():
                period = min(0.25, self.cfg.final_after / 4)
                while True:
                    await asyncio.sleep(period)
                    tracker.tick()

            sender = asyncio.create_task(send_loop())
            ticker = asyncio.create_task(tick_loop())
            await ws.send(json.dumps({"type": "ready"}))

            try:
                async for msg in ws:
                    if isinstance(msg, (bytes, bytearray)):
                        try:
                            frames.put_nowait(bytes(msg))
                        except queue.Full:
                            err_class = "Backlog"
                            abort.set()
                            await ws.close(1011, "audio backlog")
                            break
                    else:
                        try:
                            if json.loads(msg).get("type") == "end":
                                end_requested = True
                                break
                        except (ValueError, AttributeError):
                            pass
            except Exception as exc:  # pylint: disable=broad-except
                # A client that drops the connection is a normal session end.
                if not type(exc).__name__.startswith("ConnectionClosed"):
                    err_class = type(exc).__name__
        finally:
            if ticker is not None:
                ticker.cancel()
            if worker_fut is not None:
                try:
                    frames.put_nowait(None)
                except queue.Full:
                    abort.set()
                worker_err = await worker_fut
                if worker_err and not err_class:
                    err_class = worker_err
            if sender is not None:
                out.put_nowait(None)
                await sender
            self._active -= 1
            duration = self._clock() - started
            log.info(
                "session end sid=%s language=%s duration=%.1fs error=%s",
                sid, lang, duration, err_class or "none",
            )
            if self._on_session_end is not None:
                self._on_session_end(
                    {"sid": sid, "language": lang, "duration": duration,
                     "error": err_class, "finals": list(flushed)}
                )
        if end_requested:
            await ws.close(1000)


def load_transcribers(cfg: Config) -> Dict[str, object]:
    """Load one Moonshine transcriber per served language (real models)."""
    from moonshine_voice import ModelArch  # imported late, see module docstring
    from moonshine_voice.transcriber import Transcriber

    result = {}
    for lang in cfg.languages:
        path = os.path.join(cfg.model_dir, f"small-streaming-{lang}")
        started = time.monotonic()
        result[lang] = Transcriber(
            path,
            ModelArch.SMALL_STREAMING,
            update_interval=UPDATE_INTERVAL,
            options={"vad_window_duration": 0.5},
        )
        log.info("model loaded language=%s seconds=%.1f", lang, time.monotonic() - started)
    return result


async def serve_forever(server: SttServer) -> None:
    from websockets.asyncio.server import serve

    stop = asyncio.Event()
    loop = asyncio.get_running_loop()
    for sig in (signal.SIGTERM, signal.SIGINT):
        loop.add_signal_handler(sig, stop.set)
    async with serve(
        server.handler,
        server.cfg.host,
        server.cfg.port,
        process_request=server.process_request,
        max_size=MAX_MESSAGE_SIZE,
    ):
        log.info("listening port=%d languages=%s", server.cfg.port, ",".join(server.languages))
        await stop.wait()


def main() -> None:
    os.environ.setdefault("MOONSHINE_ORT_SINGLE_THREAD", "1")
    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(name)s %(message)s")
    cfg = load_config()
    server = SttServer(load_transcribers(cfg), cfg)
    asyncio.run(serve_forever(server))


if __name__ == "__main__":
    main()
