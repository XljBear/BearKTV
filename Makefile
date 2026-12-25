# 家庭 KTV 最小构建（纯 Go、无 CGO，支持任意平台交叉编译）
#   make                                  构建前端 + 本机最小二进制 bin/homektv
#   make go                               仅重编 Go（跳过前端，最快）
#   make GOOS=linux GOARCH=arm64          交叉编译到 bin/homektv-linux-arm64
#   make GOOS=windows GOARCH=amd64        交叉编译到 bin/homektv-windows-amd64.exe
#   make build-all                        一次产出 Linux / macOS / Windows 常用架构
#   make web / test / run / clean

GO          ?= go
HOST_GOOS   := $(shell $(GO) env GOOS)
HOST_GOARCH := $(shell $(GO) env GOARCH)
GOOS        ?= $(HOST_GOOS)
GOARCH      ?= $(HOST_GOARCH)
EXT         := $(if $(filter windows,$(GOOS)),.exe,)
# 交叉编译时自动按平台命名，避免覆盖本机二进制；可用 OUTPUT=... 覆盖
SUFFIX      := $(if $(filter $(HOST_GOOS)/$(HOST_GOARCH),$(GOOS)/$(GOARCH)),,-$(GOOS)-$(GOARCH))
OUTPUT      ?= bin/homektv$(SUFFIX)$(EXT)
GO_OUT      := $(CURDIR)/$(OUTPUT)

# CGO_ENABLED=0 纯 Go 静态构建，跨平台无需交叉编译器；ffmpeg/ffprobe 仅运行时依赖
# -s 去符号表，-w 去 DWARF 调试信息；-trimpath 去本地绝对路径；-buildvcs=false 不写入 VCS 信息
GO_BUILD := CGO_ENABLED=0 GOOS=$(GOOS) GOARCH=$(GOARCH) $(GO) build \
            -trimpath -buildvcs=false -ldflags="-s -w"

.PHONY: all build go web build-all test run clean

all: build

build: web go

# 最小 Go 构建：无符号表与调试信息、无本地路径、无 CGO
go:
	@mkdir -p $(dir $(GO_OUT))
	cd server && $(GO_BUILD) -o $(GO_OUT) ./cmd/server
	@echo "构建完成: $(GO_OUT) ($(GOOS)/$(GOARCH), $$(du -h $(GO_OUT) | cut -f1))"

# 前端产物平台无关，构建一次即可供所有平台 embed
web:
	cd web && npm run build
	rm -rf server/internal/api/dist
	cp -R web/dist server/internal/api/dist

# 一次性交叉编译常用平台（复用同一份 embed 前端产物）
build-all: web
	$(MAKE) go GOOS=linux GOARCH=amd64
	$(MAKE) go GOOS=linux GOARCH=arm64
	$(MAKE) go GOOS=darwin GOARCH=amd64
	$(MAKE) go GOOS=darwin GOARCH=arm64
	$(MAKE) go GOOS=windows GOARCH=amd64

test:
	cd server && CGO_ENABLED=0 $(GO) test ./...

run: build
	@if [ "$(GOOS)" != "$(HOST_GOOS)" ] || [ "$(GOARCH)" != "$(HOST_GOARCH)" ]; then \
	  echo "run 仅支持本机平台，交叉编译产物请拷贝到对应系统后运行" >&2; exit 1; fi
	DATA_DIR="$(CURDIR)/server/data" PREPARE_DIR="$(CURDIR)/.cache/prepare" \
	ADDR=:8080 TZ=Asia/Shanghai GIN_MODE=release ./$(OUTPUT)

clean:
	rm -rf bin/homektv* web/dist server/internal/api/dist
