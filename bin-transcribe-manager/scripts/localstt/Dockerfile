# Local STT sidecar (Moonshine streaming, en and es).
# Build from the monorepo root:
#   docker build -f bin-transcribe-manager/scripts/localstt/Dockerfile -t voipbin-localstt:dev .

# Stage 1: download the model files and verify their sha256 (pinned in models.sha256).
FROM public.ecr.aws/docker/library/python:3.12-slim AS models
RUN apt-get update \
    && apt-get install -y --no-install-recommends curl ca-certificates \
    && rm -rf /var/lib/apt/lists/*
COPY bin-transcribe-manager/scripts/localstt/models.sha256 /models.sha256
# Each line of models.sha256 is "<sha256>  <model>/<version>/<file>". The files
# land in /opt/models/<model>/<file>, which is the layout Moonshine loads from.
RUN set -eu; \
    base=https://download.moonshine.ai/model; \
    while read -r sum path; do \
        model=${path%%/*}; file=${path##*/}; \
        mkdir -p "/opt/models/$model"; \
        curl -fsSL --retry 3 -o "/opt/models/$model/$file" "$base/$path"; \
        echo "$sum  /opt/models/$model/$file" >> /check.sha256; \
    done < /models.sha256; \
    sha256sum -c /check.sha256

# Stage 2: runtime.
FROM public.ecr.aws/docker/library/python:3.12-slim
ENV PYTHONUNBUFFERED=1 \
    PYTHONDONTWRITEBYTECODE=1 \
    PIP_NO_CACHE_DIR=1 \
    PIP_DISABLE_PIP_VERSION_CHECK=1 \
    MOONSHINE_ORT_SINGLE_THREAD=1 \
    LOCAL_STT_LANGUAGES=en,es \
    LOCAL_STT_MAX_STREAMS=4 \
    LOCAL_STT_FINAL_AFTER=3 \
    LOCAL_STT_MODEL_DIR=/opt/models \
    LISTEN_PORT=8080

# Dependencies first: this layer changes only when requirements.txt changes.
COPY bin-transcribe-manager/scripts/localstt/requirements.txt /app/requirements.txt
RUN pip install -r /app/requirements.txt

# Models next (large, change rarely), the application last.
COPY --from=models /opt/models /opt/models
COPY bin-transcribe-manager/scripts/localstt/THIRD_PARTY_NOTICES.md /usr/share/doc/localstt/THIRD_PARTY_NOTICES.md
COPY bin-transcribe-manager/scripts/localstt/server.py /app/server.py

RUN useradd --uid 10001 --no-create-home --shell /usr/sbin/nologin localstt
USER 10001:10001
WORKDIR /app
EXPOSE 8080
CMD ["python", "/app/server.py"]
