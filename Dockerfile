# ---------- Stage 1: 构建 Vue3 + TS 三端前端（含 legacy ES5 兼容包） ----------
FROM node:20-alpine AS webbuild
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# ---------- Stage 2: 构建 Go 服务端（纯 Go SQLite，无需 CGO） ----------
FROM golang:1.27.3-alpine AS gobuild
WORKDIR /src/server
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
# 将前端产物注入 Go embed 目录，网页随二进制一起编译
COPY --from=webbuild /src/web/dist ./internal/api/dist
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/homektv ./cmd/server

# ---------- Stage 3: 运行镜像（只需单个 Go 二进制，无需外部网页文件） ----------
FROM alpine:3.21
RUN apk add --no-cache ffmpeg ca-certificates tzdata \
    && mkdir -p /var/lib/homektv /media /ads /tmp/homektv-prepare
COPY --from=gobuild /out/homektv /usr/local/bin/homektv

ENV MEDIA_ROOT=/media \
    AD_DIR=/ads \
    DATA_DIR=/var/lib/homektv \
    PREPARE_DIR=/tmp/homektv-prepare \
    ADDR=:8080 \
    PREPARE_COUNT=3 \
    PREPARE_WORKERS=2 \
    GIN_MODE=release \
    TZ=Asia/Shanghai

EXPOSE 8080
VOLUME ["/media", "/ads", "/var/lib/homektv"]
CMD ["homektv"]
