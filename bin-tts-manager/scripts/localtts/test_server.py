"""Unit tests for the local TTS sidecar. A fake sherpa engine is used, so no
model and no network are needed.

Run: pip install -r requirements.txt pytest && pytest test_server.py
(sherpa-onnx itself is not needed for the tests, numpy and scipy are.)
"""

import http.client
import json
import threading
import time
from types import SimpleNamespace

import numpy as np
import pytest

import server as srv

EN = "en_US-ljspeech-medium"
ES = "es_MX-claude-high"
OTHER = "es_ES-extra-medium"


def make_voices(tmp_path, names=(EN, ES)):
    for n in names:
        d = tmp_path / n
        d.mkdir()
        (d / f"{n}.onnx").write_bytes(b"x")
        (d / "tokens.txt").write_text("a 1\n")
    return str(tmp_path)


class FakeEngine:
    def __init__(self, name, threads, seconds=0.5, sample_rate=22050, amplitude=0.5, gate=None):
        self.name = name
        self.threads = threads
        self.seconds = seconds
        self.sample_rate = sample_rate
        self.amplitude = amplitude
        self.gate = gate
        self.calls = []
        self.lock = threading.Lock()

    def generate(self, text, sid=0, speed=1.0):
        with self.lock:
            self.calls.append((text, sid, speed))
        if self.gate is not None:
            self.gate.wait(5)
        n = int(self.seconds * self.sample_rate)
        t = np.arange(n) / self.sample_rate
        s = (self.amplitude * np.sin(2 * np.pi * 220 * t)).astype(np.float32)
        return SimpleNamespace(samples=s.tolist(), sample_rate=self.sample_rate)


class Factory:
    def __init__(self, **kw):
        self.kw = kw
        self.engines = {}

    def __call__(self, voice_dir, name, threads):
        eng = FakeEngine(name, threads, **self.kw)
        self.engines[name] = eng
        return eng


def make_app(tmp_path, names=(EN, ES), **kw):
    factory = kw.pop("factory", None) or Factory()
    app = srv.TtsApp(make_voices(tmp_path, names), engine_factory=factory, **kw)
    return app, factory


# ---- resampling and normalisation -----------------------------------------

def test_resample_22050_to_16k_uses_320_441_and_gives_the_expected_length():
    assert srv.resample_ratio(22050) == (320, 441)
    for n in (22050, 22050 * 3, 1234, 441):
        pcm = srv.to_pcm16_16k(np.zeros(n, dtype=np.float32) + 0.1, 22050)
        assert len(pcm) // 2 == -(-n * 320 // 441)  # ceil(n * 320 / 441)


def test_no_clipping_loud_input_is_scaled_down_not_clipped():
    t = np.arange(22050) / 22050
    loud = (1.5 * np.sin(2 * np.pi * 300 * t)).astype(np.float32)  # peak above full scale
    out = np.frombuffer(srv.to_pcm16_16k(loud, 22050), dtype="<i2")
    assert int(np.max(np.abs(out))) <= 32767
    # Clipping 1.5 times full scale would put about 40 percent of the samples at the limit;
    # a scaled sine has about one sample per half cycle there (under 1 percent).
    assert int(np.sum(np.abs(out) >= 32767)) < len(out) // 100
    # The shape is preserved: correlation with the resampled original is ~1.
    ref = srv.resample_poly(loud, 320, 441)
    assert np.corrcoef(out.astype(np.float64), ref)[0, 1] > 0.9999


def test_quiet_input_is_not_boosted():
    t = np.arange(22050) / 22050
    quiet = (0.25 * np.sin(2 * np.pi * 300 * t)).astype(np.float32)
    out = np.frombuffer(srv.to_pcm16_16k(quiet, 22050), dtype="<i2")
    assert 0.2 * 32767 < np.max(np.abs(out)) < 0.3 * 32767


def test_empty_audio_is_rejected():
    with pytest.raises(ValueError):
        srv.to_pcm16_16k([], 22050)


def test_16k_input_is_not_resampled():
    x = np.full(1600, 0.5, dtype=np.float32)
    out = np.frombuffer(srv.to_pcm16_16k(x, 16000), dtype="<i2")
    assert len(out) == 1600


# ---- request handling --------------------------------------------------------

def test_default_voice_by_language_base(tmp_path):
    app, f = make_app(tmp_path)
    for lang, want in (("en-US", EN), ("en", EN), ("es-ES", ES), ("es_MX", ES), ("ES", ES)):
        _, info = app.synthesize({"text": "hola", "language": lang})
        assert info["voice"] == want
    assert f.engines[EN].calls[0][1:] == (0, 1.0)  # sid 0, speed 1.0


def test_threads_are_passed_to_the_engine(tmp_path):
    app, f = make_app(tmp_path, threads=3)
    app.synthesize({"text": "x", "language": "en-US"})
    assert f.engines[EN].threads == 3


def test_environment_selects_the_default_voices(tmp_path):
    voices = make_voices(tmp_path, (EN, ES, OTHER))
    app, port = srv.load_app({
        "LOCAL_TTS_VOICES_DIR": voices,
        "LOCAL_TTS_VOICE_ES": OTHER,
        "LOCAL_TTS_THREADS": "2",
        "LOCAL_TTS_MAX_CONCURRENCY": "3",
    })
    assert app.default_voice == {"en": EN, "es": OTHER}
    assert app.threads == 2 and port == 8080


def test_defaults(tmp_path):
    app, port = srv.load_app({})
    assert app.default_voice == {"en": "en_US-ljspeech-medium", "es": "es_MX-claude-high"}
    assert app.threads == 1 and port == 8080
    assert app._slots._value == 2  # LOCAL_TTS_MAX_CONCURRENCY default


def test_request_voice_overrides_the_default(tmp_path):
    app, f = make_app(tmp_path, names=(EN, ES, OTHER))
    _, info = app.synthesize({"text": "hola", "language": "es-ES", "voice": OTHER})
    assert info["voice"] == OTHER
    assert OTHER in f.engines


def test_unknown_voice_is_400(tmp_path):
    app, _ = make_app(tmp_path)
    for voice in ("nope", "../etc", f"{EN}/../{ES}", "es_ES-davefx-medium"):
        with pytest.raises(srv.HttpError) as e:
            app.synthesize({"text": "x", "language": "en-US", "voice": voice})
        assert e.value.status == 400


def test_unsupported_language_is_400(tmp_path):
    app, _ = make_app(tmp_path)
    for lang in ("ko-KR", "de", "fr-FR"):
        with pytest.raises(srv.HttpError) as e:
            app.synthesize({"text": "x", "language": lang})
        assert e.value.status == 400


def test_empty_or_missing_text_is_400(tmp_path):
    app, _ = make_app(tmp_path)
    for body in ({"text": "", "language": "en"}, {"text": "   ", "language": "en"},
                 {"language": "en"}, {"text": 5, "language": "en"}, []):
        with pytest.raises(srv.HttpError) as e:
            app.synthesize(body)
        assert e.value.status == 400


def test_language_or_voice_is_required(tmp_path):
    app, _ = make_app(tmp_path)
    with pytest.raises(srv.HttpError) as e:
        app.synthesize({"text": "x"})
    assert e.value.status == 400
    _, info = app.synthesize({"text": "x", "voice": ES})
    assert info["voice"] == ES


def test_over_concurrency_waits_then_503_and_the_slot_is_reusable(tmp_path):
    gate = threading.Event()
    app, _ = make_app(tmp_path, max_concurrency=1, slot_wait=0.3, factory=Factory(gate=gate))
    first = threading.Thread(target=lambda: app.synthesize({"text": "x", "language": "en"}))
    first.start()
    time.sleep(0.1)
    started = time.monotonic()
    with pytest.raises(srv.HttpError) as e:
        app.synthesize({"text": "y", "language": "en"})
    waited = time.monotonic() - started
    assert e.value.status == 503
    assert 0.25 <= waited < 2
    gate.set()
    first.join(5)
    pcm, _ = app.synthesize({"text": "z", "language": "en"})
    assert pcm


def test_waiting_request_gets_the_slot_when_it_frees_up_in_time(tmp_path):
    gate = threading.Event()
    app, _ = make_app(tmp_path, max_concurrency=1, slot_wait=3, factory=Factory(gate=gate))
    res = {}
    t1 = threading.Thread(target=lambda: res.setdefault("a", app.synthesize({"text": "x", "language": "en"})))
    t1.start()
    time.sleep(0.1)
    t2 = threading.Thread(target=lambda: res.setdefault("b", app.synthesize({"text": "y", "language": "en"})))
    t2.start()
    time.sleep(0.2)
    gate.set()
    t1.join(5)
    t2.join(5)
    assert set(res) == {"a", "b"}


def test_failing_engine_is_500_and_releases_the_slot(tmp_path):
    class Boom(FakeEngine):
        def generate(self, text, sid=0, speed=1.0):
            raise RuntimeError("secret text must not be logged")

    app, _ = make_app(tmp_path, max_concurrency=1, factory=lambda d, n, t: Boom(n, t))
    for _ in range(3):
        with pytest.raises(srv.HttpError) as e:
            app.synthesize({"text": "x", "language": "en"})
        assert e.value.status == 500


def test_engine_with_no_audio_is_500(tmp_path):
    app, _ = make_app(tmp_path, factory=Factory(seconds=0))
    with pytest.raises(srv.HttpError) as e:
        app.synthesize({"text": "x", "language": "en"})
    assert e.value.status == 500


def test_engine_is_shared_between_threads(tmp_path):
    app, f = make_app(tmp_path, max_concurrency=4)
    ts = [threading.Thread(target=lambda: app.synthesize({"text": "x", "language": "en"})) for _ in range(4)]
    [t.start() for t in ts]
    [t.join(5) for t in ts]
    assert len(f.engines) == 1 and len(f.engines[EN].calls) == 4


def test_preload_fails_when_a_default_voice_is_missing(tmp_path):
    app, _ = make_app(tmp_path, names=(EN,))
    with pytest.raises(RuntimeError):
        app.preload()


def test_logs_do_not_contain_the_text(tmp_path, caplog):
    app, _ = make_app(tmp_path)
    with caplog.at_level("DEBUG"):
        app.synthesize({"text": "confidential sentence", "language": "en"})
    assert "confidential" not in caplog.text


# ---- over real HTTP ----------------------------------------------------------

@pytest.fixture
def http_server(tmp_path):
    app, factory = make_app(tmp_path, slot_wait=0.3)
    server = srv.make_server(app, "127.0.0.1", 0)
    t = threading.Thread(target=server.serve_forever, daemon=True)
    t.start()
    yield server.server_address[1], app, factory
    server.shutdown()
    server.server_close()


def call(port, method, path, body=None, raw=None):
    c = http.client.HTTPConnection("127.0.0.1", port, timeout=5)
    data = raw if raw is not None else (json.dumps(body).encode() if body is not None else None)
    c.request(method, path, body=data, headers={"Content-Type": "application/json"})
    r = c.getresponse()
    return r.status, dict(r.getheaders()), r.read()


def test_healthz_lists_voices(http_server):
    port, _, _ = http_server
    status, headers, body = call(port, "GET", "/healthz")
    assert status == 200 and headers["Content-Type"] == "application/json"
    assert json.loads(body) == {"status": "ok", "voices": sorted([EN, ES])}


def test_synthesize_returns_raw_pcm16_16k_with_headers(http_server):
    port, _, _ = http_server
    status, headers, body = call(port, "POST", "/v1/synthesize", {"text": "Hello", "language": "en-US"})
    assert status == 200
    assert headers["Content-Type"] == "application/octet-stream"
    assert headers["X-Sample-Rate"] == "16000"
    assert int(headers["Content-Length"]) == len(body)
    assert len(body) // 2 == -(-int(0.5 * 22050) * 320 // 441)  # 0.5 s of audio at 16 kHz
    assert len(body) % 2 == 0


def test_http_errors(http_server):
    port, _, _ = http_server
    assert call(port, "POST", "/v1/synthesize", {"text": "", "language": "en"})[0] == 400
    assert call(port, "POST", "/v1/synthesize", {"text": "x", "language": "ko"})[0] == 400
    assert call(port, "POST", "/v1/synthesize", {"text": "x", "language": "en", "voice": "nope"})[0] == 400
    assert call(port, "POST", "/v1/synthesize", raw=b"not json")[0] == 400
    assert call(port, "POST", "/v1/other", {"text": "x"})[0] == 404
    assert call(port, "GET", "/nothing")[0] == 404
    status, _, body = call(port, "POST", "/v1/synthesize", {"text": "x" * (srv.MAX_TEXT_CHARS + 1), "language": "en"})
    assert status == 413


def test_http_503_when_all_slots_are_busy(tmp_path):
    gate = threading.Event()
    app, _ = make_app(tmp_path, max_concurrency=1, slot_wait=0.3, factory=Factory(gate=gate))
    server = srv.make_server(app, "127.0.0.1", 0)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    port = server.server_address[1]
    try:
        t = threading.Thread(target=lambda: call(port, "POST", "/v1/synthesize", {"text": "x", "language": "en"}))
        t.start()
        time.sleep(0.15)
        status, headers, _ = call(port, "POST", "/v1/synthesize", {"text": "y", "language": "en"})
        assert status == 503 and headers.get("Retry-After") == "1"
        gate.set()
        t.join(5)
        assert call(port, "POST", "/v1/synthesize", {"text": "z", "language": "en"})[0] == 200
    finally:
        gate.set()
        server.shutdown()
        server.server_close()


def test_deeply_nested_json_is_a_400():
    """A deeply nested body is a client error, not a dropped connection."""

    class FakeApp:
        def healthz(self):
            return {"status": "ok"}

        def synthesize(self, req):
            raise AssertionError("must not be reached")

    httpd = srv.make_server(FakeApp(), "127.0.0.1", 0)
    t = threading.Thread(target=httpd.serve_forever, daemon=True)
    t.start()
    try:
        body = b"[" * 200000
        c = http.client.HTTPConnection("127.0.0.1", httpd.server_address[1], timeout=10)
        c.request("POST", "/v1/synthesize", body=body, headers={"Content-Type": "application/json"})
        assert c.getresponse().status == 400
    finally:
        httpd.shutdown()
        httpd.server_close()


def _serve_fake():
    class FakeApp:
        def healthz(self):
            return {"status": "ok"}

        def synthesize(self, req):
            raise srv.HttpError(400, "bad request") if not isinstance(req.get("language"), str) else AssertionError("unexpected")

    httpd = srv.make_server(FakeApp(), "127.0.0.1", 0)
    threading.Thread(target=httpd.serve_forever, daemon=True).start()
    return httpd


def test_oversized_and_missing_length_close_the_connection():
    httpd = _serve_fake()
    try:
        port = httpd.server_address[1]
        c = http.client.HTTPConnection("127.0.0.1", port, timeout=10)
        c.putrequest("POST", "/v1/synthesize")
        c.putheader("Content-Length", str(srv.MAX_BODY_BYTES + 1))
        c.endheaders()
        r = c.getresponse()
        assert r.status == 413
        r.read()
        # the body was not read, so the server must end the connection instead of keeping it alive
        assert c.sock.recv(1) == b""
    finally:
        httpd.shutdown()
        httpd.server_close()


def test_non_string_language_is_a_400():
    httpd = _serve_fake()
    try:
        c = http.client.HTTPConnection("127.0.0.1", httpd.server_address[1], timeout=10)
        c.request("POST", "/v1/synthesize", body=json.dumps({"language": {"a": 1}, "text": "x"}), headers={"Content-Type": "application/json"})
        assert c.getresponse().status == 400
    finally:
        httpd.shutdown()
        httpd.server_close()


def test_handler_has_a_socket_timeout():
    class FakeApp:
        def healthz(self):
            return {}

    assert srv.make_handler(FakeApp()).timeout == 30
