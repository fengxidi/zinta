# Zinta 构建自动化。
#
#   make           # 显示所有目标
#   make build     # 构建 bin/zinta(含版本注入)
#   make ci        # 格式检查 + vet + 全部测试

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo v0.1.0)
BINDIR  ?= bin
BINARY  := $(BINDIR)/zinta
GO      ?= go
# 镜像仓库前缀(从环境变量 REGISTRY 获取;也可用 make REGISTRY= 覆盖)
REGISTRY  ?=
IMAGE     ?= $(REGISTRY)/zinta-hub:$(VERSION)
WEB_IMAGE ?= $(REGISTRY)/zinta-web:$(VERSION)
LDFLAGS := -s -w -X zinta/internal/protocol.Version=$(VERSION)

.DEFAULT_GOAL := help

.PHONY: help build test race vet fmt fmt-check lint tidy ci clean docker docker-hub docker-push docker-web docker-web-push docker-web-run push web-install web-build web-dev desktop-install desktop-sidecar desktop-dev desktop-build desktop-test genquery

help: ## 显示本帮助
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z_-]+:.*## / {printf "  \033[36m%-16s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

build: ## 构建 zinta(注入当前版本号)
	@mkdir -p $(BINDIR)
	$(GO) build -trimpath -ldflags '$(LDFLAGS)' -o $(BINARY) ./cmd/zinta
	@$(BINARY) version

test: ## 运行全部单元与 e2e 测试
	$(GO) test ./internal/... -count=1

race: ## 运行测试并开启竞态检测
	$(GO) test -race ./internal/... -count=1

vet: ## go vet 静态检查
	$(GO) vet ./internal/... ./cmd/...

fmt: ## 格式化代码
	gofmt -w internal/ cmd/

fmt-check: ## 检查格式(CI 用;有未格式化文件则失败)
	@out="$$(gofmt -l internal/ cmd/)"; if [ -n "$$out" ]; then echo "unformatted files:"; echo "$$out"; exit 1; fi

lint: ## golangci-lint(未安装则跳过)
	@if command -v golangci-lint >/dev/null 2>&1; then golangci-lint run ./...; else echo "golangci-lint not installed; skipped"; fi

tidy: ## go mod tidy
	$(GO) mod tidy

ci: fmt-check vet test ## CI 入口:格式 + 静态检查 + 测试

genquery: ## 生成 GORM Gen 类型安全查询代码
	$(GO) run ./cmd/genquery

# ---- 前端(web/ 构建产物输出到 internal/hubui/static,由 Go embed)----

web-install: ## 安装前端依赖(首次或依赖变更后)
	cd web && npm install

web-build: ## 构建管理面板到 internal/hubui/static
	cd web && npm run build

web-dev: ## 前端开发模式(5173 端口,/api 代理到本地 hub)
	cd web && npm run dev

# ---- 桌面端(Tauri 2 + React + Go Sidecar)----

desktop-install: ## 安装桌面端依赖
	cd desktop && npm install

desktop-sidecar: ## 构建桌面端 Go Sidecar
	cd desktop && ZINTA_VERSION=$(VERSION) npm run sidecar

desktop-dev: ## 启动桌面端开发模式
	cd desktop && npm run tauri dev

desktop-build: ## 构建 Linux 桌面安装包
	cd desktop && ZINTA_VERSION=$(VERSION) npm run tauri build

desktop-test: ## 运行桌面端前端测试和 production build
	cd desktop && npm test && npm run build

clean: ## 清理构建产物
	rm -rf $(BINDIR)

docker: ## 构建 Hub 镜像(<仓库>/zinta-hub:<版本>)
	docker build --build-arg VERSION=$(VERSION) -t $(IMAGE) .

docker-push: docker ## 构建并推送 Hub 镜像到仓库(REGISTRY= 可覆盖)
	docker push $(IMAGE)

docker-hub: ## 容器方式启动 hub(默认 SQLite;设置 MYSQL_DSN 可切换 MySQL)
	docker run --rm -p 7788:7788 -v zinta-data:/var/lib/zinta \
	  $(IMAGE) hub --addr :7788 --data-dir /var/lib/zinta \
	  $(if $(MYSQL_DSN),--mysql-dsn "$(MYSQL_DSN)",)

docker-web: ## 构建面板镜像(<仓库>/zinta-web:<版本>,nginx 独立部署)
	docker build --build-arg VERSION=$(VERSION) -t $(WEB_IMAGE) web

docker-web-push: docker-web ## 构建并推送面板镜像到仓库
	docker push $(WEB_IMAGE)

docker-web-run: ## 容器方式启动管理面板(需先设置 HUB_UPSTREAM 环境变量)
	docker run --rm -p 8080:80 -e HUB_UPSTREAM=$${HUB_UPSTREAM:?please export HUB_UPSTREAM first} $(WEB_IMAGE)

push: docker-push docker-web-push ## 构建并推送两张镜像(Hub + 面板)
