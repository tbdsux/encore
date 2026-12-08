# syntax=docker/dockerfile:1
# The optional AI worker. The image holds code and the ML stack only: models download at runtime
# into the /models volume, never at build time and never into git (plan §11.3).
# Build from this directory: docker build -t encore-ai-separator workers/ai-separator

FROM python:3.14.10-slim-trixie AS build
# diffq, an audio-separator dependency, ships only as source.
RUN apt-get update && apt-get install -y --no-install-recommends gcc libc6-dev \
    && rm -rf /var/lib/apt/lists/*
COPY --from=ghcr.io/astral-sh/uv:0.13.12 /uv /usr/local/bin/uv
ENV UV_COMPILE_BYTECODE=1 \
    UV_LINK_MODE=copy \
    UV_PYTHON_DOWNLOADS=never
WORKDIR /app
COPY pyproject.toml uv.lock README.md ./
RUN --mount=type=cache,target=/root/.cache/uv \
    uv sync --locked --no-dev --extra separator --no-install-project
COPY src src
RUN --mount=type=cache,target=/root/.cache/uv \
    uv sync --locked --no-dev --extra separator --no-editable

FROM python:3.14.10-slim-trixie
RUN apt-get update && apt-get install -y --no-install-recommends ffmpeg \
    && rm -rf /var/lib/apt/lists/*
COPY --from=build /app/.venv /app/.venv
RUN install -d -o 65532 -g 65532 /models
# librosa's numba code caches what it compiles, and the venv is read-only for the worker user.
ENV PATH=/app/.venv/bin:$PATH \
    NUMBA_CACHE_DIR=/tmp/numba \
    PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1 \
    ENCORE_MODELS_DIR=/models
VOLUME /models
USER 65532:65532
ENTRYPOINT ["ai-separator"]
