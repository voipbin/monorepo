"""Unit tests for the local STT sidecar. A fake Moonshine stream is used, so no
model and no network are needed.

Run: pip install -r requirements.txt pytest && pytest test_server.py
"""

import asyncio
import json
import threading
import time
from dataclasses import dataclass

import pytest
from websockets.asyncio.client import connect
from websockets.asyncio.server import serve
from websockets.exceptions import InvalidStatus

import server as srv


# ---- fakes ---------------------------------------------------------------

@dataclass
class Line:
    line_id: int
    text: str


@dataclass
class LineTextChanged:
    line: Line


@dataclass
class LineCompleted:
    line: Line


class FakeStream:
    """Emits scripted events on the N-th add_audio call (1 based)."""

    def __init__(self, script):
        self.script = script
        self.calls = []  # (number of samples, sample rate)
        self.listeners = []
        self.started = False
        self.stopped = False
        self.closed = False
        self.on_stop = []  # events emitted by stop()

    def add_listener(self, fn):
        self.listeners.append(fn)

    def start(self):
        self.started = True

    def add_audio(self, audio, sample_rate=16000):
        self.calls.append((len(audio), sample_rate))
        for ev in self.script.get(len(self.calls), []):
            for fn in self.listeners:
                fn(ev)

    def stop(self):
        self.stopped = True
        for ev in self.on_stop:
            for fn in self.listeners:
                fn(ev)

    def close(self):
        self.closed = True


class FakeTranscriber:
    def __init__(self, script=None):
        self.script = script or {}
        self.streams = []

    def create_stream(self, update_interval=None, **kwargs):
        st = FakeStream(self.script)
        self.streams.append(st)
        return st


def tc(line_id, text):
    return LineTextChanged(Line(line_id, text))


def done(line_id, text):
    return LineCompleted(Line(line_id, text))


class Recorder:
    def __init__(self):
        self.out = []

    def __call__(self, kind, text):
        self.out.append((kind, text))


class Clock:
    def __init__(self):
        self.t = 100.0

    def __call__(self):
        return self.t


def tracker(final_after=3.0):
    rec, clock = Recorder(), Clock()
    return srv.LineTracker(rec, final_after, clock), rec, clock


# ---- LineTracker: contract (a) to (d) and the idle final --------------------

def test_interim_only_for_non_empty_text():
    t, rec, _ = tracker()
    t.on_text_changed(1, "")
    t.on_text_changed(1, "   ")
    assert rec.out == []
    t.on_text_changed(1, " hello ")
    assert rec.out == [("interim", "hello")]


def test_one_final_per_completed_line():
    t, rec, _ = tracker()
    t.on_text_changed(1, "hello")
    t.on_completed(1, "hello there")
    t.on_text_changed(2, "bye")
    t.on_completed(2, "bye")
    assert [o for o in rec.out if o[0] == "final"] == [("final", "hello there"), ("final", "bye")]


def test_empty_completed_line_after_interim_sends_last_interim_text():
    t, rec, _ = tracker()
    t.on_text_changed(1, "good morning")
    t.on_completed(1, "")
    assert rec.out == [("interim", "good morning"), ("final", "good morning")]


def test_line_without_text_sends_no_final():
    t, rec, _ = tracker()
    t.on_completed(7, "")
    t.on_text_changed(8, "")
    t.on_completed(8, "   ")
    assert rec.out == []
    t.flush()
    assert rec.out == []


def test_completed_line_with_text_but_no_prior_interim_sends_final():
    t, rec, _ = tracker()
    t.on_completed(1, "straight to final")
    assert rec.out == [("final", "straight to final")]


def test_idle_final_then_unchanged_completed_sends_no_second_final():
    t, rec, clock = tracker(final_after=3)
    t.on_text_changed(1, "book a table")
    clock.t += 2.9
    t.tick()
    assert rec.out == [("interim", "book a table")]
    clock.t += 0.2
    t.tick()
    assert rec.out == [("interim", "book a table"), ("final", "book a table")]
    t.on_completed(1, "book a table")
    assert [o for o in rec.out if o[0] == "final"] == [("final", "book a table")]


def test_idle_final_then_empty_completed_sends_no_second_final():
    t, rec, clock = tracker(final_after=3)
    t.on_text_changed(1, "book a table")
    clock.t += 3
    t.tick()
    t.on_completed(1, "")
    assert [o for o in rec.out if o[0] == "final"] == [("final", "book a table")]


def test_idle_final_then_text_change_is_interim_again_and_final_at_completed():
    t, rec, clock = tracker(final_after=3)
    t.on_text_changed(1, "book a table")
    clock.t += 3
    t.tick()
    # The line continues: the extension only is sent, not the earlier part.
    t.on_text_changed(1, "book a table for two")
    t.on_completed(1, "book a table for two people")
    assert rec.out == [
        ("interim", "book a table"),
        ("final", "book a table"),
        ("interim", "for two"),
        ("final", "for two people"),
    ]


def test_idle_final_then_revised_text_sends_the_full_text():
    t, rec, clock = tracker(final_after=3)
    t.on_text_changed(1, "book a table")
    clock.t += 3
    t.tick()
    t.on_text_changed(1, "look a table for two")
    t.on_completed(1, "look a table for two")
    assert rec.out[-2:] == [("interim", "look a table for two"), ("final", "look a table for two")]


def test_idle_timer_is_armed_again_after_each_text_change():
    t, rec, clock = tracker(final_after=3)
    for text in ("a", "a b", "a b c", "a b c d"):
        t.on_text_changed(1, text)
        clock.t += 2
        t.tick()
    assert [o for o in rec.out if o[0] == "final"] == []
    clock.t += 1
    t.tick()
    assert [o for o in rec.out if o[0] == "final"] == [("final", "a b c d")]


def test_idle_final_is_sent_once_per_idle_period():
    t, rec, clock = tracker(final_after=3)
    t.on_text_changed(1, "once")
    clock.t += 10
    t.tick()
    clock.t += 10
    t.tick()
    assert [o for o in rec.out if o[0] == "final"] == [("final", "once")]


def test_flush_sends_open_lines_as_final_with_last_interim_text():
    t, rec, _ = tracker()
    t.on_text_changed(1, "first part")
    t.on_text_changed(1, "first part and more")
    t.on_text_changed(2, "other line")
    t.flush()
    finals = [o for o in rec.out if o[0] == "final"]
    assert finals == [("final", "first part and more"), ("final", "other line")]
    assert t.open_lines() == 0
    t.flush()
    assert [o for o in rec.out if o[0] == "final"] == finals


def test_flush_does_not_repeat_an_idle_final():
    t, rec, clock = tracker(final_after=3)
    t.on_text_changed(1, "already final")
    clock.t += 3
    t.tick()
    t.flush()
    assert [o for o in rec.out if o[0] == "final"] == [("final", "already final")]


def test_every_interim_is_followed_by_a_final_for_its_line():
    t, rec, clock = tracker(final_after=3)
    t.on_text_changed(1, "x")
    t.on_text_changed(1, "x y")
    t.on_text_changed(2, "z")
    t.on_completed(1, "")
    clock.t += 5
    t.tick()
    t.flush()
    kinds = [k for k, _ in rec.out]
    assert kinds.count("final") == 2
    assert kinds[-1] == "final"


# ---- config ------------------------------------------------------------------

def test_config_defaults():
    cfg = srv.load_config({})
    assert cfg.languages == ["en", "es"]
    assert cfg.max_streams == 4
    assert cfg.final_after == 3.0
    assert cfg.port == 8080


def test_config_rejects_unknown_language_and_legacy_values():
    with pytest.raises(ValueError):
        srv.load_config({"LOCAL_STT_LANGUAGES": "en,de"})
    with pytest.raises(ValueError):
        srv.load_config({"LOCAL_STT_LANGUAGES": ""})
    assert srv.load_config({"LOCAL_STT_LANGUAGES": "en"}).languages == ["en"]


def test_base_language():
    assert srv.base_language("en-US") == "en"
    assert srv.base_language("ES_mx") == "es"
    assert srv.base_language("") == ""


# ---- server over a real WebSocket -------------------------------------------

class Harness:
    def __init__(self, transcribers, max_streams=4, final_after=3.0):
        self.cfg = srv.Config(languages=["en", "es"], max_streams=max_streams,
                              final_after=final_after, host="127.0.0.1", port=0)
        self.ended = []
        self.ended_evt = threading.Event()
        self.server = srv.SttServer(transcribers, self.cfg, on_session_end=self._ended)

    def _ended(self, info):
        self.ended.append(info)

    async def __aenter__(self):
        self._srv = serve(self.server.handler, "127.0.0.1", 0,
                          process_request=self.server.process_request,
                          max_size=srv.MAX_MESSAGE_SIZE)
        await self._srv.__aenter__()
        self.port = self._srv.sockets[0].getsockname()[1]
        return self

    async def __aexit__(self, *exc):
        await self._srv.__aexit__(*exc)

    def url(self, lang="en"):
        return f"ws://127.0.0.1:{self.port}/v1/stream?language={lang}"

    async def wait_ended(self, n, timeout=3.0):
        end = time.monotonic() + timeout
        while len(self.ended) < n:
            assert time.monotonic() < end, "session did not end"
            await asyncio.sleep(0.01)


FRAME = b"\x01\x00" * 160  # 320 bytes, 20 ms of slin 8 kHz


def run(coro):
    return asyncio.run(asyncio.wait_for(coro, 20))


def test_ready_message_and_8khz_input_is_passed_with_its_sample_rate():
    tr = FakeTranscriber()

    async def go():
        async with Harness({"en": tr, "es": FakeTranscriber()}) as h:
            async with connect(h.url("en")) as ws:
                assert json.loads(await ws.recv()) == {"type": "ready"}
                for _ in range(3):
                    await ws.send(FRAME)
                await ws.send(json.dumps({"type": "end"}))
                with pytest.raises(Exception):
                    while True:
                        await ws.recv()
            await h.wait_ended(1)

    run(go())
    st = tr.streams[0]
    assert st.started and st.stopped and st.closed
    assert st.calls == [(160, 8000)] * 3


def test_odd_sized_frames_keep_sample_alignment():
    tr = FakeTranscriber()

    async def go():
        async with Harness({"en": tr}) as h:
            async with connect(h.url("en")) as ws:
                await ws.recv()
                await ws.send(FRAME[:101])
                await ws.send(FRAME[101:])
                await ws.send(json.dumps({"type": "end"}))
                try:
                    await ws.recv()
                except Exception:
                    pass
            await h.wait_ended(1)

    run(go())
    assert sum(n for n, _ in tr.streams[0].calls) == 160


def test_interim_and_final_are_delivered_as_json():
    script = {
        1: [tc(1, "hello")],
        2: [tc(1, "hello there")],
        3: [done(1, "hello there")],
        4: [tc(2, "")],
        5: [done(2, "")],
    }
    tr = FakeTranscriber(script)

    async def go():
        got = []
        async with Harness({"en": tr}) as h:
            async with connect(h.url("en")) as ws:
                await ws.recv()
                for _ in range(5):
                    await ws.send(FRAME)
                for _ in range(3):
                    got.append(json.loads(await asyncio.wait_for(ws.recv(), 5)))
        return got

    assert run(go()) == [
        {"type": "interim", "text": "hello"},
        {"type": "interim", "text": "hello there"},
        {"type": "final", "text": "hello there"},
    ]


def test_idle_final_over_the_wire_then_unchanged_completed_is_suppressed():
    script = {1: [tc(1, "wait for it")], 40: [done(1, "wait for it")]}
    tr = FakeTranscriber(script)

    async def go():
        got = []
        async with Harness({"en": tr}, final_after=0.3) as h:
            async with connect(h.url("en")) as ws:
                await ws.recv()
                await ws.send(FRAME)
                got.append(json.loads(await asyncio.wait_for(ws.recv(), 5)))  # interim
                got.append(json.loads(await asyncio.wait_for(ws.recv(), 5)))  # idle final
                for _ in range(40):
                    await ws.send(FRAME)
                await ws.send(json.dumps({"type": "end"}))
                with pytest.raises(Exception):
                    while True:
                        got.append(json.loads(await asyncio.wait_for(ws.recv(), 5)))
        return got

    assert run(go()) == [
        {"type": "interim", "text": "wait for it"},
        {"type": "final", "text": "wait for it"},
    ]


def test_end_message_flushes_open_line_as_final():
    tr = FakeTranscriber({1: [tc(1, "left open")]})

    async def go():
        got = []
        async with Harness({"en": tr}) as h:
            async with connect(h.url("en")) as ws:
                await ws.recv()
                await ws.send(FRAME)
                got.append(json.loads(await asyncio.wait_for(ws.recv(), 5)))
                await ws.send(json.dumps({"type": "end"}))
                got.append(json.loads(await asyncio.wait_for(ws.recv(), 5)))
        return got

    assert run(go()) == [
        {"type": "interim", "text": "left open"},
        {"type": "final", "text": "left open"},
    ]


def test_stream_stop_events_are_delivered_before_the_flush():
    tr = FakeTranscriber({1: [tc(1, "tail")]})
    orig = tr.create_stream

    def create(**kw):
        st = orig(**kw)
        st.on_stop = [done(1, "tail of the call")]
        return st

    tr.create_stream = create

    async def go():
        got = []
        async with Harness({"en": tr}) as h:
            async with connect(h.url("en")) as ws:
                await ws.recv()
                await ws.send(FRAME)
                got.append(json.loads(await asyncio.wait_for(ws.recv(), 5)))
                await ws.send(json.dumps({"type": "end"}))
                got.append(json.loads(await asyncio.wait_for(ws.recv(), 5)))
        return got

    assert run(go())[-1] == {"type": "final", "text": "tail of the call"}


def test_connection_close_flushes_open_line_before_the_stream_is_closed():
    tr = FakeTranscriber({1: [tc(1, "dropped mid sentence")]})

    async def go():
        async with Harness({"en": tr}) as h:
            async with connect(h.url("en")) as ws:
                await ws.recv()
                await ws.send(FRAME)
                await ws.recv()  # interim
            await h.wait_ended(1)
            return h.ended[0]

    info = run(go())
    assert info["finals"] == [{"text": "dropped mid sentence"}]
    assert info["error"] is None
    assert tr.streams[0].stopped and tr.streams[0].closed


def test_http_503_at_the_stream_limit_before_the_upgrade():
    async def go():
        async with Harness({"en": FakeTranscriber()}, max_streams=1) as h:
            async with connect(h.url("en")) as first:
                assert json.loads(await first.recv()) == {"type": "ready"}
                with pytest.raises(InvalidStatus) as exc:
                    async with connect(h.url("en")):
                        pass
                return exc.value.response.status_code

    assert run(go()) == 503


def test_stream_slot_is_reusable_after_a_session_ends():
    async def go():
        async with Harness({"en": FakeTranscriber()}, max_streams=1) as h:
            for n in (1, 2, 3):
                async with connect(h.url("en")) as ws:
                    assert json.loads(await ws.recv()) == {"type": "ready"}
                await h.wait_ended(n)
            assert h.server.free_slots == 1

    run(go())


def test_http_400_for_unsupported_or_unserved_language():
    async def go():
        codes = {}
        async with Harness({"en": FakeTranscriber()}) as h:  # es is not served
            for lang in ("ko", "de", "", "es"):
                with pytest.raises(InvalidStatus) as exc:
                    async with connect(h.url(lang)):
                        pass
                codes[lang] = exc.value.response.status_code
            with pytest.raises(InvalidStatus) as exc:
                async with connect(f"ws://127.0.0.1:{h.port}/v1/stream"):
                    pass
            codes["missing"] = exc.value.response.status_code
        return codes

    assert run(go()) == {"ko": 400, "de": 400, "": 400, "es": 400, "missing": 400}


def test_language_with_region_is_accepted():
    async def go():
        async with Harness({"en": FakeTranscriber(), "es": FakeTranscriber()}) as h:
            async with connect(h.url("es-ES")) as ws:
                assert json.loads(await ws.recv()) == {"type": "ready"}

    run(go())


def test_healthz_lists_languages_and_free_slots():
    import http.client

    async def go():
        async with Harness({"en": FakeTranscriber(), "es": FakeTranscriber()}, max_streams=3) as h:
            def get():
                c = http.client.HTTPConnection("127.0.0.1", h.port, timeout=3)
                c.request("GET", "/healthz")
                r = c.getresponse()
                return r.status, r.getheader("Content-Type"), json.loads(r.read())

            before = await asyncio.get_running_loop().run_in_executor(None, get)
            async with connect(h.url("en")) as ws:
                await ws.recv()
                during = await asyncio.get_running_loop().run_in_executor(None, get)
            return before, during

    before, during = run(go())
    assert before == (200, "application/json", {"status": "ok", "languages": ["en", "es"], "free_slots": 3})
    assert during[2]["free_slots"] == 2


def test_stream_start_failure_closes_without_ready_and_frees_the_slot():
    class Broken(FakeTranscriber):
        def create_stream(self, **kw):
            raise RuntimeError("boom")

    async def go():
        async with Harness({"en": Broken()}, max_streams=1) as h:
            async with connect(h.url("en")) as ws:
                with pytest.raises(Exception):
                    await ws.recv()
            await h.wait_ended(1)
            assert h.server.free_slots == 1
            return h.ended[0]["error"]

    assert run(go()) == "RuntimeError"


def test_worker_failure_closes_the_connection_and_logs_only_the_class():
    class Bad(FakeStream):
        def add_audio(self, audio, sample_rate=16000):
            raise ValueError("secret text must not be logged")

    class T(FakeTranscriber):
        def create_stream(self, **kw):
            return Bad({})

    async def go():
        async with Harness({"en": T()}) as h:
            async with connect(h.url("en")) as ws:
                await ws.recv()
                await ws.send(FRAME)
                with pytest.raises(Exception):
                    await asyncio.wait_for(ws.recv(), 5)
            await h.wait_ended(1)
            return h.ended[0]["error"]

    assert run(go()) == "ValueError"


def test_logs_do_not_contain_text(caplog):
    tr = FakeTranscriber({1: [tc(1, "confidential words"), done(1, "confidential words")]})

    async def go():
        async with Harness({"en": tr}) as h:
            async with connect(h.url("en")) as ws:
                await ws.recv()
                await ws.send(FRAME)
                await ws.recv()
                await ws.recv()
            await h.wait_ended(1)

    with caplog.at_level("DEBUG"):
        run(go())
    # Only this module's logger: the websockets library logs frames at DEBUG
    # level, which a deployment does not enable.
    mine = "\n".join(r.getMessage() for r in caplog.records if r.name == "localstt")
    assert "confidential" not in mine
    assert "session end" in mine


# progress messages (VOIP-1762): the sign that the model took the audio


def _recv_all(ws, timeout=1.0):
    async def go():
        out = []
        try:
            while True:
                out.append(json.loads(await asyncio.wait_for(ws.recv(), timeout)))
        except Exception:  # pylint: disable=broad-except
            pass
        return out

    return go()


def test_progress_is_sent_once_per_second_of_processed_audio_and_is_no_result():
    tr = FakeTranscriber()

    async def go():
        async with Harness({"en": tr}) as h:
            async with connect(h.url("en")) as ws:
                assert json.loads(await ws.recv()) == {"type": "ready"}
                for _ in range(125):  # 2.5 s
                    await ws.send(FRAME)
                msgs = await _recv_all(ws)
                await ws.send(json.dumps({"type": "end"}))
            await h.wait_ended(1)
            return msgs, h.ended[0]

    msgs, ended = run(go())
    assert [m["type"] for m in msgs] == ["progress", "progress"]
    assert all(m["text"] == "" for m in msgs)
    assert ended["finals"] == []


def test_progress_continues_over_non_speech_without_any_text():
    tr = FakeTranscriber()

    async def go():
        async with Harness({"en": tr}) as h:
            async with connect(h.url("en")) as ws:
                await ws.recv()
                for _ in range(300):  # 6 s of audio, the model never sends a line
                    await ws.send(FRAME)
                msgs = await _recv_all(ws)
            await h.wait_ended(1)
            return msgs

    msgs = run(go())
    assert [m["type"] for m in msgs] == ["progress"] * 6


def test_progress_stops_while_the_model_call_does_not_return():
    release = threading.Event()

    class Blocking(FakeStream):
        def add_audio(self, audio, sample_rate=16000):
            super().add_audio(audio, sample_rate)
            if len(self.calls) > 50:
                release.wait(5)

    class T(FakeTranscriber):
        def create_stream(self, **kw):
            return Blocking({})

    async def go():
        async with Harness({"en": T()}) as h:
            async with connect(h.url("en")) as ws:
                await ws.recv()
                for _ in range(150):  # 3 s, the model hangs from the 51st frame on
                    await ws.send(FRAME)
                msgs = await _recv_all(ws)
                release.set()
            await h.wait_ended(1)
            return msgs

    msgs = run(go())
    assert [m["type"] for m in msgs] == ["progress"]  # only the first second


def test_progress_counts_only_samples_that_the_model_took_with_odd_sized_input():
    tr = FakeTranscriber()

    async def go():
        async with Harness({"en": tr}) as h:
            async with connect(h.url("en")) as ws:
                await ws.recv()
                data = FRAME * 50  # 1 s
                # odd sized pieces: the last byte of 1 s is held back until the next piece
                await ws.send(data[:-1])
                first = await _recv_all(ws, 1.0)
                await ws.send(data[-1:])
                second = await _recv_all(ws, 1.0)
            await h.wait_ended(1)
            return first, second

    first, second = run(go())
    assert first == []
    assert [m["type"] for m in second] == ["progress"]


def test_progress_is_exact_with_chunks_that_do_not_divide_a_second():
    tr = FakeTranscriber()
    chunk = b"\x01\x00" * 5000  # 5000 samples per message

    async def go():
        async with Harness({"en": tr}) as h:
            async with connect(h.url("en")) as ws:
                await ws.recv()
                for _ in range(5):  # 25000 samples: 3 full seconds plus 1000 samples
                    await ws.send(chunk)
                msgs = await _recv_all(ws)
            await h.wait_ended(1)
            return msgs

    assert [m["type"] for m in run(go())] == ["progress"] * 3
