# syntax=docker/dockerfile:1
# The optional AI worker. The image holds code only: models download at runtime into the
# /models volume, never at build time and never into git (plan §11.3).
# Build from this directory: docker build -t encore-ai-separator workers/ai-separator

FROM python:3.14.10-slim-trixie
# shortcut: no runtime dependencies yet, so the sources run in place; install with
# `uv sync --locked --no-dev` once the ML stack lands.
COPY src /app/src
RUN install -d -o 65532 -g 65532 /models
ENV PYTHONPATH=/app/src \
    PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1 \
    ENCORE_MODELS_DIR=/models
VOLUME /models
USER 65532:65532
ENTRYPOINT ["python", "-m", "ai_separator"]
