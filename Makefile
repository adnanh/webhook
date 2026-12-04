GO ?= go
OS ?= darwin freebsd linux openbsd
ARCHS ?= 386 arm amd64 arm64
INSTALL_DIR ?= /usr/local/bin
BINARY_NAME ?= webhook
TYPE ?= full
RELEASE_TYPES ?= $(TYPE)
PYTHON ?= python3
RELEASE_DIR ?= build
BUILD_DIR = $(if $(filter full,$(TYPE)),build,build/types/$(TYPE))
TYPE_FLAGS = $(if $(filter webhook hub agent,$(TYPE)),-tags $(TYPE))
COMMAND := ./cmd/webhook
LDFLAGS ?=
VERSION ?=
BUILD_ID ?= t$(shell date -u +%Y%m%d%H%M%S)
VERSION_FLAGS = $(if $(VERSION),-X main.version=$(VERSION))

.DEFAULT_GOAL := help
.PHONY: help all check-type build build-dev install test vet deps tidy clean release release-all release-linux release-linux-x86 release-linux-arm64 release-windows demo smoke

help: ## 显示可用命令
	@awk 'BEGIN {FS = ":.*?## "} /^[a-zA-Z0-9_-]+:.*?## / {printf "%-20s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

all: build test ## 构建并测试

check-type:
	@case "$(TYPE)" in full|webhook|hub|agent) ;; *) echo "当前支持 TYPE=full、webhook、hub 或 agent"; exit 2 ;; esac

build: check-type ## 构建 full（默认）、webhook、hub 或 agent；裁剪版输出到 build/types/
	@mkdir -p "$(BUILD_DIR)"
	$(GO) build $(TYPE_FLAGS) -trimpath -ldflags="$(VERSION_FLAGS) $(LDFLAGS)" -o "$(BUILD_DIR)/$(BINARY_NAME)$(if $(filter windows,$(shell $(GO) env GOOS)),.exe,)" $(COMMAND)

build-dev: ## 构建带递增预发布版本的本地测试二进制，需要 VERSION=X.Y.Z
	@test -n "$(VERSION)" || { echo "用法：make build-dev VERSION=X.Y.Z"; exit 2; }
	$(MAKE) build VERSION="$(VERSION)-dev.$(BUILD_ID)"

install: build ## 安装到 INSTALL_DIR（保留 BINARY_NAME 自定义）
	install -d "$(INSTALL_DIR)"
	install -m 0755 "$(BUILD_DIR)/$(BINARY_NAME)$(if $(filter windows,$(shell $(GO) env GOOS)),.exe,)" "$(INSTALL_DIR)/$(BINARY_NAME)$(if $(filter windows,$(shell $(GO) env GOOS)),.exe,)"

test: check-type ## 执行完整测试；支持 TYPE=webhook/hub/agent
	$(GO) test $(TYPE_FLAGS) ./...

vet: check-type ## 执行 Go 静态检查；支持 TYPE=webhook/hub/agent
	$(GO) vet $(TYPE_FLAGS) ./...

deps: ## 下载 go.mod 锁定的依赖（不升级版本）
	$(GO) mod download

tidy: ## 整理模块依赖（修改 go.mod/go.sum 后需检查差异）
	$(GO) mod tidy

demo: build ## 构建无副作用的演示命令，然后按 examples/README.md 启动
	$(GO) build -o build/demo-hook$(if $(filter windows,$(shell $(GO) env GOOS)),.exe,) ./examples/demo-hook

smoke: ## 自动运行全部本机演示（需要 Python 3）
	python3 scripts/smoke-examples.py

# Shared with CI; preserve full archive names and select other roles explicitly.
release: check-type ## 为 OS/ARCHS 打包所选类型，默认 full；RELEASE_TYPES 可指定多类
	$(PYTHON) scripts/release.py build --output "$(RELEASE_DIR)" --go "$(GO)" --os $(OS) --arch $(ARCHS) --types $(RELEASE_TYPES) --version "$(VERSION)" --ldflags="$(LDFLAGS)"

release-all: ## 为 OS/ARCHS 打包四种真实构建
	$(MAKE) release RELEASE_TYPES="full webhook hub agent"

release-linux: ## 为 Linux 打包
	$(MAKE) release OS=linux

release-linux-x86: ## 为 Linux amd64 打包（兼容已有命令）
	$(MAKE) release OS=linux ARCHS=amd64

release-linux-arm64: ## 为 Linux arm64 打包
	$(MAKE) release OS=linux ARCHS=arm64

release-windows: ## 为 Windows 打包
	$(MAKE) release OS=windows

clean: ## 清理构建产物
	rm -rf build dist
	rm -f webhook webhook.exe
