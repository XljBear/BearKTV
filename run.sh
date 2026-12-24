#!/usr/bin/env bash
# 家庭 KTV 源码直跑脚本（无需 Docker）
# 用法:
#   ./run.sh          构建前端(如未构建)并启动 Go 服务，单端口 :8080 提供三端页面
#   ./run.sh dev      后端 + Vite 热更新开发模式（前端 :5173，代理 /api 与 WebSocket）
#   ./run.sh build    仅编译前端与后端二进制到 bin/homektv
#   ./run.sh server   直接运行已编译的 bin/homektv
set -euo pipefail

ROOT="$(cd "$(dirname "$0")" && pwd)"
MODE="${1:-start}"

# 定位 Go（优先 PATH，其次本机指定安装路径）
GO_BIN="$(command -v go || true)"
if [ -z "$GO_BIN" ] && [ -x "/Users/stupidbear/go/go1.27.3/bin/go" ]; then
  GO_BIN="/Users/stupidbear/go/go1.27.3/bin/go"
fi
if [ -z "$GO_BIN" ]; then
  echo "未找到 Go，请安装 Go 1.24+ 或把 go 加入 PATH" >&2
  exit 1
fi

for tool in ffmpeg ffprobe node npm; do
  if ! command -v "$tool" >/dev/null 2>&1; then
    echo "缺少依赖: $tool（macOS 可执行 brew install ffmpeg node）" >&2
    exit 1
  fi
done

# 所有运行时目录默认落在项目内，绝不写入系统只读目录
export MEDIA_ROOT="${MEDIA_ROOT:-$ROOT/media}"
export AD_DIR="${AD_DIR:-$ROOT/ads}"
export DATA_DIR="${DATA_DIR:-$ROOT/data}"
export PREPARE_DIR="${PREPARE_DIR:-$ROOT/.cache/prepare}"
export ADDR="${ADDR:-:8080}"
export ADMIN_USER="${ADMIN_USER:-admin}"
export ADMIN_PASSWORD="${ADMIN_PASSWORD:-ktv123456}"
export PREPARE_COUNT="${PREPARE_COUNT:-6}"
export PREPARE_WORKERS="${PREPARE_WORKERS:-2}"
export TZ="${TZ:-Asia/Shanghai}"

mkdir -p "$MEDIA_ROOT" "$AD_DIR" "$DATA_DIR" "$PREPARE_DIR" "$ROOT/bin"

build_web() {
  if [ ! -d "$ROOT/web/node_modules" ]; then
    echo "==> 安装前端依赖"
    (cd "$ROOT/web" && npm ci --no-audit --no-fund)
  fi
  echo "==> 构建 Vue3 + TS 三端前端（含老安卓电视 ES5 兼容包）"
  (cd "$ROOT/web" && npm run build)
}

sync_embed_web() {
  if [ ! -f "$ROOT/web/dist/index.html" ]; then
    build_web
  fi
  echo "==> 同步网页产物到 Go embed 目录"
  rm -rf "$ROOT/server/internal/api/dist"
  cp -R "$ROOT/web/dist" "$ROOT/server/internal/api/dist"
}

build_server() {
  sync_embed_web
  echo "==> 编译 Go 后端（网页已通过 go:embed 打包进二进制）"
  (cd "$ROOT/server" && "$GO_BIN" build -o "$ROOT/bin/homektv" ./cmd/server)
}

cleanup() {
  if [ -n "${BACKEND_PID:-}" ]; then
    kill "$BACKEND_PID" 2>/dev/null || true
    wait "$BACKEND_PID" 2>/dev/null || true
  fi
}
trap cleanup EXIT INT TERM

case "$MODE" in
  build)
    build_web
    build_server
    echo "构建完成: $ROOT/bin/homektv 与 $ROOT/web/dist"
    ;;
  server)
    if [ ! -x "$ROOT/bin/homektv" ]; then build_server; fi
    exec "$ROOT/bin/homektv"
    ;;
  dev)
    sync_embed_web
    echo "==> 启动后端 (Go) :8080"
    (cd "$ROOT/server" && exec "$GO_BIN" run ./cmd/server) &
    BACKEND_PID=$!
    echo "==> 启动前端 (Vite 热更新) :5173"
    (cd "$ROOT/web" && exec npm run dev -- --host 0.0.0.0) &
    FRONTEND_PID=$!
    echo ""
    echo "手机点歌: http://localhost:5173/"
    echo "后台管理: http://localhost:5173/admin.html"
    echo "电视大屏: http://localhost:5173/tv.html"
    echo "按 Ctrl+C 退出"
    wait "$BACKEND_PID" "$FRONTEND_PID"
    ;;
  start|"")
    if [ ! -x "$ROOT/bin/homektv" ]; then
      build_server
    fi
    PORT="${ADDR##*:}"
    echo ""
    echo "家庭KTV 已启动（单端口 ${PORT}）："
    echo "  手机点歌: http://localhost:${PORT}/"
    echo "  后台管理: http://localhost:${PORT}/admin"
    echo "  电视大屏: http://localhost:${PORT}/tv"
    echo "  数据目录: ${DATA_DIR}   只读曲库: ${MEDIA_ROOT}"
    echo "  默认账号: ${ADMIN_USER} / ${ADMIN_PASSWORD}"
    echo ""
    exec "$ROOT/bin/homektv"
    ;;
  *)
    echo "用法: ./run.sh [start|dev|build|server]" >&2
    exit 1
    ;;
esac
