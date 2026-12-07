# localtts: local TTS sidecar (Piper voices through sherpa-onnx)

Python sidecar that synthesizes speech with Piper voices (sherpa-onnx 1.13.8, CPU) for `bin-tts-manager`. Its own container; the Go service stays `CGO_ENABLED=0`. **This image contains GPL-3.0 code** (espeak-ng inside sherpa-onnx 1.13.8); see `THIRD_PARTY_NOTICES`, `LICENSE-GPL-3.0` and `SOURCE_OFFER`. They and the source archives are in the image under `/usr/share/doc/localtts/`.

## Protocol (port 8080)

- `GET /healthz` returns `{"status":"ok","voices":["en_US-ljspeech-medium","es_MX-claude-high"]}`.
- `POST /v1/synthesize` with JSON `{"text":"...","language":"en-US","voice":""}` returns raw PCM16 little endian mono 16 kHz (`Content-Type: application/octet-stream`, `X-Sample-Rate: 16000`). Piper's 22.05 kHz output is resampled with `scipy.signal.resample_poly(up=320, down=441)`; the signal is scaled down only if it would exceed full scale (no clipping).
- Voice: `voice` if given (an installed voice directory name), else the default of the language base (`en` or `es`). 400 for empty text, unsupported language, voice not installed. 503 after waiting 5 s for a free slot (`LOCAL_TTS_MAX_CONCURRENCY`).

## Environment

| Variable | Default | Meaning |
|---|---|---|
| `LOCAL_TTS_VOICE_EN` | `en_US-ljspeech-medium` | default English voice (public domain) |
| `LOCAL_TTS_VOICE_ES` | `es_MX-claude-high` | default Spanish voice (Apache-2.0) |
| `LOCAL_TTS_THREADS` | `1` | `num_threads` of the sherpa engine |
| `LOCAL_TTS_MAX_CONCURRENCY` | `2` | parallel syntheses |
| `LISTEN_PORT` | `8080` | listen port |

Voices live in `/opt/voices/<name>/` (`<name>.onnx`, `tokens.txt`, `espeak-ng-data`).

## Build, test, run

```bash
docker build -f bin-tts-manager/scripts/localtts/Dockerfile -t voipbin-localtts:dev .
docker run --rm --cpus 1 --memory 1g -p 8080:8080 voipbin-localtts:dev

# unit tests (fake engine, no network, no model)
cd bin-tts-manager/scripts/localtts
pip install numpy==2.5.5 scipy==1.18.1 pytest && pytest test_server.py
```

Thread safety: one engine per voice is shared by the synthesis threads (the espeak-ng call is under a process wide mutex in sherpa-onnx 1.13.8; see the docstring of `server.py`).
