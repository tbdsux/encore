# syntax=docker/dockerfile:1
# The self-hosted Encore server: one static binary with the web app embedded, and the ffmpeg it
# reads music folders with.
# Build from the repository root: docker build -f apps/server/Dockerfile -t encore-server .

FROM oven/bun:1.4.5 AS web
WORKDIR /src
COPY . .
# No lifecycle scripts: the root `prepare` installs git hooks, and there is no .git here.
RUN --mount=type=cache,target=/root/.bun/install/cache \
    bun install --frozen-lockfile --ignore-scripts --filter @encore/web
RUN bun run --cwd apps/web build

FROM golang:1.27.4-alpine AS server
ARG VERSION=dev
WORKDIR /src
COPY core core
COPY apps/server apps/server
COPY --from=web /src/apps/web/dist/client apps/server/web
WORKDIR /src/apps/server
# GOWORK=off: the go.mod replace finds ../../core, so the desktop module need not be here.
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOWORK=off go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" \
    -o /out/encore-server .

FROM alpine:3.24.4
# ffprobe comes with it. Not pinned: Alpine keeps only a release's latest build.
# /data is open to any user, so `docker run --user` can be the one who owns the music.
RUN apk add --no-cache ffmpeg && mkdir -m 1777 /data
COPY --from=server /out/encore-server /usr/local/bin/encore-server
ENV ENCORE_ADDR=:8080 \
    ENCORE_DATA_DIR=/data
VOLUME /data
EXPOSE 8080
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/encore-server"]
