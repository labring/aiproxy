FROM node:22-alpine AS frontend-builder

WORKDIR /aiproxy/web

COPY ./web/ ./

RUN corepack pnpm install --frozen-lockfile && corepack pnpm run build

FROM golang:1.27-alpine AS builder

WORKDIR /aiproxy/core

COPY ./ /aiproxy

COPY --from=frontend-builder /aiproxy/web/dist/ /aiproxy/core/public/dist/

RUN sh scripts/swag.sh

RUN go build -trimpath -ldflags "-s -w" -o aiproxy

FROM alpine:latest

RUN apk add --no-cache ca-certificates tzdata ffmpeg curl su-exec && \
    rm -rf /var/cache/apk/* && \
    addgroup -g 1000 -S aiproxy && \
    adduser -u 1000 -S -G aiproxy -H -h /aiproxy -s /sbin/nologin aiproxy && \
    mkdir -p /aiproxy && \
    chown aiproxy:aiproxy /aiproxy

WORKDIR /aiproxy

VOLUME /aiproxy

COPY --from=builder /aiproxy/core/aiproxy /usr/local/bin/aiproxy
COPY docker-entrypoint.sh /usr/local/bin/docker-entrypoint.sh

# The server runs as uid 1000. PUID and PGID name the user the entrypoint
# switches to when the container is started as root to prepare a mounted
# data directory.
ENV PUID=1000 PGID=1000 UMASK=022

ENV FFMPEG_ENABLED=true

EXPOSE 3000

USER 1000:1000

ENTRYPOINT ["docker-entrypoint.sh"]
