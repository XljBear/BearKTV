# 家庭 KTV 最小构建
#   make          构建前端（含 embed 同步）+ 最小化 Go 二进制
#   make go       仅重新编译 Go 后端（跳过前端，最快）
#   make web      仅重新构建前端并同步到 Go embed 目录
#   make test     运行 Go 测试
#   make run      构建并启动服务
#   make clean    清理构建产物

GO      ?= go
OUTPUT  ?= bin/homektv
GO_OUT  := $(CURDIR)/$(OUTPUT)
# -s 去符号表，-w 去 DWARF 调试信息；-trimpath 去本地绝对路径；-buildvcs=false 不写入 VCS 信息
GO_BUILD := CGO_ENABLED=0 $(GO) build -trimpath -buildvcs=false -ldflags="-s -w"

.PHONY: all build go web test run clean

all: build

build: web go

# 最小 Go 构建：纯 Go（无 CGO）、无符号表与调试信息、无本地路径
go:
	@mkdir -p $(dir $(GO_OUT))
	cd server && $(GO_BUILD) -o $(GO_OUT) ./cmd/server
	@echo "构建完成: $(GO_OUT) ($$(du -h $(GO_OUT) | cut -f1))"

web:
	cd web && npm run build
	rm -rf server/internal/api/dist
	cp -R web/dist server/internal/api/dist

test:
	cd server && CGO_ENABLED=0 $(GO) test ./...

run: build
	DATA_DIR="$(CURDIR)/server/data" PREPARE_DIR="$(CURDIR)/.cache/prepare" \
	ADDR=:8080 TZ=Asia/Shanghai GIN_MODE=release ./$(OUTPUT)

clean:
	rm -rf $(GO_OUT) web/dist server/internal/api/dist
