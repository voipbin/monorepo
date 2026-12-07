# localstt: local STT sidecar (Moonshine streaming)

Python sidecar that serves Moonshine streaming speech recognition (`small-streaming-en`, `small-streaming-es`, MIT) to `bin-transcribe-manager` over WebSocket. Runs in its own container; the Go service stays `CGO_ENABLED=0`.

## Protocol (port 8080)

- `GET /healthz` returns `{"status":"ok","languages":["en","es"],"free_slots":N}`.
- `WebSocket /v1/stream?language=<en|es>`. Refused before the upgrade with HTTP 400 (language missing, not en/es, or not served) or 503 (`LOCAL_STT_MAX_STREAMS` reached). After the upgrade the server sends `{"type":"ready"}`.
- Client sends binary frames: slin 8 kHz mono 16 bit little endian (320 bytes per 20 ms). They go to Moonshine with `sample_rate=8000`; Moonshine resamples.
- Server sends `{"type":"interim"|"final","text":"..."}`. Contract (interim only for non-empty text; one final per completed line with text; an empty completed line that had an interim sends the last interim text; flush of the open line at session end; idle final after `LOCAL_STT_FINAL_AFTER` seconds) is in the module docstring of `server.py` and the design document.
- Server sends `{"type":"progress","text":""}` about once per second of audio that the model has processed (the model call has returned), with or without text. It is not a result (never a final, no text). `bin-transcribe-manager` takes it as the sign that the model is alive while the audio is a tone, music or noise, for which the model sends nothing; when the model hangs, it stops.
- Optional client text message `{"type":"end"}`: process the queued audio, flush open lines as finals, close with 1000. A plain close flushes too, but the finals cannot be delivered any more.

## Environment

| Variable | Default | Meaning |
|---|---|---|
| `LOCAL_STT_LANGUAGES` | `en,es` | served languages (models for both are in the image) |
| `LOCAL_STT_MAX_STREAMS` | `4` | concurrent streams, above it HTTP 503 |
| `LOCAL_STT_FINAL_AFTER` | `3` | seconds without a text change before an idle final |
| `LISTEN_PORT` | `8080` | listen port |
| `MOONSHINE_ORT_SINGLE_THREAD` | `1` (image) | one ONNX Runtime thread per stream, so the container CPU limit holds |

Logs contain only the session id, language, duration and error class. Never text or audio.

## Build, test, run

```bash
# image (monorepo root as context); models are downloaded and sha256 checked at build time
docker build -f bin-transcribe-manager/scripts/localstt/Dockerfile -t voipbin-localstt:dev .
docker run --rm --cpus 2 --memory 1536m -p 8080:8080 voipbin-localstt:dev

# unit tests (fake Moonshine stream, no network, no model)
cd bin-transcribe-manager/scripts/localstt
pip install numpy==2.5.5 websockets==17.4 pytest && pytest test_server.py
```

## Models and licenses

Pinned in `models.sha256` (model name, version, file, sha256). Licenses and the source of the evidence: `THIRD_PARTY_NOTICES.md`.
