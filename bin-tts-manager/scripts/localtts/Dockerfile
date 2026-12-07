# Local TTS sidecar (Piper voices through sherpa-onnx 1.13.8).
# Build from the monorepo root:
#   docker build -f bin-tts-manager/scripts/localtts/Dockerfile -t voipbin-localtts:dev .
#
# This image contains GPL-3.0 code (espeak-ng, statically linked into
# sherpa-onnx 1.13.8). The license text, the notices, the written source offer
# and the corresponding source archives are under /usr/share/doc/localtts/.

# Stage 1: voices and source archives, each verified against a pinned sha256.
FROM public.ecr.aws/docker/library/python:3.12-slim AS fetch
RUN apt-get update \
    && apt-get install -y --no-install-recommends curl ca-certificates bzip2 \
    && rm -rf /var/lib/apt/lists/*
COPY bin-tts-manager/scripts/localtts/voices.sha256 bin-tts-manager/scripts/localtts/sources.sha256 /
RUN set -eu; \
    mkdir -p /dl /voices; cd /dl; \
    rel=https://github.com/k2-fsa/sherpa-onnx/releases/download/tts-models; \
    while read -r sum file; do curl -fsSL --retry 3 -o "$file" "$rel/$file"; done < /voices.sha256; \
    sha256sum -c /voices.sha256; \
    for f in vits-piper-*.tar.bz2; do tar xjf "$f" -C /voices; done; \
    cd /voices; \
    for d in vits-piper-*; do mv "$d" "${d#vits-piper-}"; done; \
    # Both voices carry the same espeak-ng-data: keep one copy and link it.
    first=; \
    for d in */; do d=${d%/}; \
        if [ -z "$first" ]; then first=$d; continue; fi; \
        diff -r "$first/espeak-ng-data" "$d/espeak-ng-data"; \
        rm -rf "$d/espeak-ng-data"; \
    done; \
    mv "$first/espeak-ng-data" /voices/espeak-ng-data; \
    for d in */; do d=${d%/}; [ "$d" = espeak-ng-data ] && continue; ln -s ../espeak-ng-data "$d/espeak-ng-data"; done; \
    ls -laR /voices | grep -v '^-' | head -30; test ! -e /voices/es_MX-claude-high/espeak-ng-data/espeak-ng-data
RUN set -eu; \
    mkdir -p /source; cd /source; \
    curl -fsSL --retry 3 -o sherpa-onnx-v1.13.8.tar.gz \
        https://github.com/k2-fsa/sherpa-onnx/archive/refs/tags/v1.13.8.tar.gz; \
    curl -fsSL --retry 3 -o espeak-ng-ed530aa113046142eb5115cf2fc9157854d0ffe1.zip \
        https://github.com/csukuangfj/espeak-ng/archive/ed530aa113046142eb5115cf2fc9157854d0ffe1.zip; \
    curl -fsSL --retry 3 -o piper-phonemize-f3ff95afc03640bc1399e113e83361192a2fafb4.zip \
        https://github.com/csukuangfj/piper-phonemize/archive/f3ff95afc03640bc1399e113e83361192a2fafb4.zip; \
    sha256sum -c /sources.sha256

# Stage 2: runtime.
FROM public.ecr.aws/docker/library/python:3.12-slim
ENV PYTHONUNBUFFERED=1 \
    PYTHONDONTWRITEBYTECODE=1 \
    PIP_NO_CACHE_DIR=1 \
    PIP_DISABLE_PIP_VERSION_CHECK=1 \
    LOCAL_TTS_VOICE_EN=en_US-ljspeech-medium \
    LOCAL_TTS_VOICE_ES=es_MX-claude-high \
    LOCAL_TTS_THREADS=1 \
    LOCAL_TTS_MAX_CONCURRENCY=2 \
    LOCAL_TTS_VOICES_DIR=/opt/voices \
    LISTEN_PORT=8080

# Dependencies first: this layer changes only when requirements.txt changes.
COPY bin-tts-manager/scripts/localtts/requirements.txt /app/requirements.txt
RUN pip install -r /app/requirements.txt

# Voices, then the license material and source archives, then the application.
COPY --from=fetch /voices /opt/voices
COPY --from=fetch /source /usr/share/doc/localtts/source
COPY bin-tts-manager/scripts/localtts/THIRD_PARTY_NOTICES /usr/share/doc/localtts/THIRD_PARTY_NOTICES
COPY bin-tts-manager/scripts/localtts/LICENSE-GPL-3.0 /usr/share/doc/localtts/LICENSE-GPL-3.0
COPY bin-tts-manager/scripts/localtts/SOURCE_OFFER /usr/share/doc/localtts/SOURCE_OFFER
COPY bin-tts-manager/scripts/localtts/server.py /app/server.py

RUN useradd --uid 10001 --no-create-home --shell /usr/sbin/nologin localtts
USER 10001:10001
WORKDIR /app
EXPOSE 8080
CMD ["python", "/app/server.py"]
