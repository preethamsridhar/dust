# syntax=docker/dockerfile:1

# ---- web: build the browser app (React, uses packages/core in the browser)
FROM node:24-alpine AS web
WORKDIR /src
RUN corepack enable
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml tsconfig.base.json ./
COPY packages/core/package.json packages/core/
COPY apps/server/package.json apps/server/
COPY apps/web/package.json apps/web/
RUN pnpm install --frozen-lockfile --filter @dust/web...
COPY packages/core packages/core
COPY apps/web apps/web
RUN pnpm --filter @dust/web build

# ---- server: one static Go binary (pure-Go SQLite, so no cgo and no libc needed)
FROM golang:1.26-alpine AS server
WORKDIR /src
COPY apps/server/go.mod apps/server/go.sum ./
RUN go mod download
COPY apps/server/cmd cmd
COPY apps/server/internal internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/dust ./cmd/dust

# ---- runtime: the binary plus the static web app
FROM alpine:3.22
ENV HOST=0.0.0.0 \
    PORT=8787 \
    DUST_DB=/data/dust.db \
    DUST_WEB_DIR=/app/web
# uid 1000, as the old Node image's "node" user: volumes made by earlier versions stay writable.
RUN adduser -D -H -u 1000 dust && mkdir -p /data && chown dust:dust /data
WORKDIR /app
COPY --from=server /out/dust ./dust
COPY --from=web /src/apps/web/dist ./web
USER dust
VOLUME ["/data"]
EXPOSE 8787
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s \
  CMD wget -qO- "http://127.0.0.1:${PORT}/api/health" >/dev/null || exit 1
CMD ["/app/dust"]
