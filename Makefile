# ━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━
# TFT Copilot - Makefile
# ━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━

# ── 变量 ──────────────────────────────────────────────────────────────────────

BINARY     := tft-copilot
BUILD_DIR  := ./bin
MAIN       := ./main.go

# 数据目录
METADATA_DIR  := ./metadata/tft-meta/data
KNOWLEDGE_DIR := ./tft/knowledge/data
UPDATE_SCRIPT := ./scripts/update_cn_knowledge.py
OPGG_MCP_SCRIPT := ./scripts/update_opgg_mcp_mvp.py
PYTHON        := python3

# Go 工具
GOFMT      := gofmt
GOVET      := go vet
GOLINT     := golangci-lint

# 版本信息（从 git 读取，CI 环境没有 git 时降级为 unknown）
GIT_TAG    := $(shell git describe --tags --abbrev=0 2>/dev/null || echo "unknown")
GIT_COMMIT := $(shell git rev-parse --short HEAD 2>/dev/null || echo "unknown")
BUILD_TIME := $(shell date '+%Y-%m-%d %H:%M:%S')

# 编译时注入版本信息（注入到 tft 包，main 和 /health 共用同一份）
VERSION_PKG := github.com/sagerlabs/awesome/tft
LDFLAGS := -X '$(VERSION_PKG).Version=$(GIT_TAG)' \
           -X '$(VERSION_PKG).GitCommit=$(GIT_COMMIT)' \
           -X '$(VERSION_PKG).BuildTime=$(BUILD_TIME)'

# ── 默认目标 ──────────────────────────────────────────────────────────────────

.DEFAULT_GOAL := help

.PHONY: help
help: ## 显示帮助信息
	@echo ""
	@echo "TFT Copilot - 可用命令："
	@echo ""
	@awk 'BEGIN {FS = ":.*##"} /^[a-zA-Z_-]+:.*##/ { printf "  \033[36m%-20s\033[0m %s\n", $$1, $$2 }' $(MAKEFILE_LIST)
	@echo ""

# ── 开发 ──────────────────────────────────────────────────────────────────────

.PHONY: run
run: ## 本地启动服务（需要先配置环境变量）
	go run $(MAIN)

.PHONY: run-deepseek
run-deepseek: ## 使用 DeepSeek 启动（需要设置 OPENAI_API_KEY）
	LLM_PROVIDER=deepseek \
	OPENAI_BASE_URL=https://api.deepseek.com \
	OPENAI_MODEL=deepseek-chat \
	go run $(MAIN)

.PHONY: run-openai
run-openai: ## 使用 OpenAI 启动（需要设置 OPENAI_API_KEY）
	LLM_PROVIDER=openai \
	OPENAI_MODEL=gpt-4o-mini \
	go run $(MAIN)

.PHONY: run-ark
run-ark: ## 使用火山引擎豆包启动（需要设置 ARK_API_KEY 和 ARK_MODEL_ID）
	LLM_PROVIDER=ark \
	go run $(MAIN)

# ── 构建 ──────────────────────────────────────────────────────────────────────

.PHONY: build
build: data-check ## 编译二进制（输出到 ./bin/tft-copilot）
	@mkdir -p $(BUILD_DIR)
	go build -ldflags "$(LDFLAGS)" -o $(BUILD_DIR)/$(BINARY) $(MAIN)
	@echo "✅ 构建完成: $(BUILD_DIR)/$(BINARY)"

.PHONY: build-linux
build-linux: data-check ## 交叉编译 Linux amd64（用于部署服务器）
	@mkdir -p $(BUILD_DIR)
	GOOS=linux GOARCH=amd64 \
	go build -ldflags "$(LDFLAGS)" -o $(BUILD_DIR)/$(BINARY)-linux-amd64 $(MAIN)
	@echo "✅ Linux 构建完成: $(BUILD_DIR)/$(BINARY)-linux-amd64"

.PHONY: build-mac
build-mac: data-check ## 交叉编译 macOS arm64（Apple Silicon）
	@mkdir -p $(BUILD_DIR)
	GOOS=darwin GOARCH=arm64 \
	go build -ldflags "$(LDFLAGS)" -o $(BUILD_DIR)/$(BINARY)-darwin-arm64 $(MAIN)
	@echo "✅ macOS 构建完成: $(BUILD_DIR)/$(BINARY)-darwin-arm64"

.PHONY: release
release: ## 打包云服务器一键部署包（Linux 双架构 + 安装脚本，输出 dist/*.tar.gz）
	./deploy/build-release.sh

.PHONY: publish
publish: ## 一键打包+上传+远程安装：make publish SERVER=root@1.2.3.4（需 ssh 免密 + 远端 sudo）
	@[ -n "$(SERVER)" ] || { echo "❌ 用法: make publish SERVER=root@<服务器IP>"; exit 1; }
	./deploy/publish.sh "$(SERVER)"

# ── 容器 ──────────────────────────────────────────────────────────────────────

DOCKER_IMAGE := tft-copilot:latest

.PHONY: docker-build
docker-build: data-check ## 构建 Docker 镜像（注入版本信息）
	docker build \
	  --build-arg VERSION="$(GIT_TAG)" \
	  --build-arg GIT_COMMIT="$(GIT_COMMIT)" \
	  --build-arg BUILD_TIME="$(BUILD_TIME)" \
	  -t $(DOCKER_IMAGE) .
	@echo "✅ 镜像构建完成: $(DOCKER_IMAGE)"

.PHONY: docker-run
docker-run: ## 本地运行容器（需先 export LLM_PROVIDER/OPENAI_API_KEY 等）
	docker run --rm -p 8080:8080 \
	  -e LLM_PROVIDER -e OPENAI_API_KEY -e OPENAI_BASE_URL -e OPENAI_MODEL \
	  $(DOCKER_IMAGE)

.PHONY: compose-up
compose-up: ## docker compose 启动（读取 .env）
	docker compose up --build

# ── 数据 ──────────────────────────────────────────────────────────────────────

.PHONY: data
data: ## 拉取最新中文数据并拆分到 knowledge（可传 PATCH_NOTE_URL=官方公告链接）
	@echo "📦 开始更新 TFT knowledge 数据..."
	$(PYTHON) $(UPDATE_SCRIPT) $(if $(PATCH_NOTE_URL),--patch-note-url "$(PATCH_NOTE_URL)")
	@$(PYTHON) scripts/fetch_qq_comps.py
	@echo "✅ knowledge 数据更新完成"

.PHONY: data-local
data-local: ## 使用本地 metadata JSON 重新生成 knowledge（不访问网络）
	@echo "📦 使用本地 metadata 重新生成 knowledge..."
	$(PYTHON) $(UPDATE_SCRIPT) --skip-fetch
	@echo "✅ knowledge 数据生成完成"

.PHONY: data-enrich
data-qq: ## 接入国服官网阵容（真实站位 / 运营文案 / 作者署名；需联网，写入 team_comps/qq*.json）
	@$(PYTHON) scripts/fetch_qq_comps.py

data-enrich: ## 为已有 team_comps 补全分阶段棋盘/站位/防刺客/标签（不联网、不重拉数据）
	@$(PYTHON) scripts/enrich_comp_stages.py --knowledge-dir $(KNOWLEDGE_DIR)

.PHONY: data-opgg-mvp
data-opgg-mvp: ## 从 OP.GG MCP 拉取最小 knowledge（默认最多 20 套，可传 LIMIT=20）
	@echo "📦 从 OP.GG MCP 更新最小 TFT knowledge..."
	$(PYTHON) $(OPGG_MCP_SCRIPT) --limit $(if $(LIMIT),$(LIMIT),20)
	@echo "✅ OP.GG MCP MVP knowledge 数据更新完成"

.PHONY: data-opgg-mvp-check
data-opgg-mvp-check: ## 使用 OP.GG MCP 响应样例做 dry-run 校验（可传 INPUT_RESPONSE=/path/response.json）
	@echo "🔍 校验 OP.GG MCP MVP 数据管线..."
	$(PYTHON) $(OPGG_MCP_SCRIPT) --dry-run $(if $(INPUT_RESPONSE),--input-response "$(INPUT_RESPONSE)")
	@echo "✅ OP.GG MCP MVP 数据管线校验完成"

.PHONY: data-check
data-check: ## 权威数据校验（DATA-02）：非空/截断/引用/反向冲突/混版本/hash，退出码做构建门禁
	@echo "🔍 数据校验（权威入口）..."
	@go run ./cmd/tft-data-check -metadata $(METADATA_DIR) -knowledge $(KNOWLEDGE_DIR)
	@echo "✅ 数据校验通过"

.PHONY: data-check-baseline
data-check-baseline: ## 写入 entity 计数基线（供 data-check 骤变对比）
	@go run ./cmd/tft-data-check -metadata $(METADATA_DIR) -knowledge $(KNOWLEDGE_DIR) -baseline .data-check-baseline.json -write-baseline

# ── 测试 ──────────────────────────────────────────────────────────────────────

.PHONY: test
test: ## 运行所有单元测试
	go test ./... -v -count=1

.PHONY: test-tft
test-tft: ## 只运行 tft 包的测试
	go test ./tft/... -v -count=1

# 前端安全渲染测试（FIX-04）：需要 jsdom（npm i jsdom）。
# jsdom 装在别的目录时可用 NODE_PATH=/path/to/node_modules make test-frontend。
.PHONY: test-frontend
test-frontend: ## 运行前端 XSS/清洗器测试（node --test + jsdom）
	@if node -e "require('jsdom')" 2>/dev/null; then \
		node --test --test-timeout=300000 --test-force-exit frontend/test/; \
	else \
		echo "⚠️  未找到 jsdom，跳过前端测试（npm i jsdom 后重跑）"; \
	fi

# 数据发布契约测试（DATA-01）：Go 与 Python 对同一批 fixture 互通验证。
# 可用 PYTHON=<path> 指定解释器（需 Python 3.10+，无第三方依赖）。
DATA_CONTRACTS_PY ?= $(shell command -v python3 2>/dev/null)
.PHONY: test-data-contracts
test-data-contracts: ## 运行数据发布契约测试（Go + Python 互通）
	go test ./tft/release/... -count=1
	@if [ -n "$(DATA_CONTRACTS_PY)" ]; then \
		cd metadata/tft-meta && $(DATA_CONTRACTS_PY) -m unittest test_release_contracts; \
	else \
		echo "⚠️  未找到 python3，跳过 Python 侧契约测试"; \
	fi

.PHONY: feedback-report
feedback-report: ## 汇总 rejected 反馈样本，输出复盘报告（可传 FILE=路径）
	go run ./cmd/tft-feedback-report $(if $(FILE),-file "$(FILE)")

.PHONY: replay-eval-demo
replay-eval-demo: ## 离线演示自动回放评测（不依赖服务/LLM），设计见 docs/replay-eval-design.md
	go run ./cmd/tft-replay-eval -mode demo -file cmd/tft-replay-eval/testdata/demo_cases.jsonl

.PHONY: replay-eval
replay-eval: ## 对运行中的服务回放 rejected 样本（可传 ADDR=、FILE=、MAX=）
	go run ./cmd/tft-replay-eval -mode http $(if $(ADDR),-addr "$(ADDR)") $(if $(FILE),-file "$(FILE)") $(if $(MAX),-max $(MAX))

.PHONY: test-cover
test-cover: ## 运行测试并生成覆盖率报告
	@mkdir -p $(BUILD_DIR)
	go test ./... -coverprofile=$(BUILD_DIR)/coverage.out
	go tool cover -html=$(BUILD_DIR)/coverage.out -o $(BUILD_DIR)/coverage.html
	@echo "✅ 覆盖率报告: $(BUILD_DIR)/coverage.html"

.PHONY: test-api
test-api: ## 用 curl 测试本地接口（需要服务已启动）
	@echo "--- 健康检查 ---"
	curl -s http://localhost:8080/v1/tft/health | jq .
	@echo ""
	@echo "--- 主接口：NLU JSON ---"
	curl -s -X POST http://localhost:8080/v1/tft/nlu \
		-H "Content-Type: application/json" \
		-d '{"input":"当前版本最强的三套阵容是什么？"}' | jq .
	@echo ""
	@echo "--- 主接口：NLU SSE ---"
	curl -X POST http://localhost:8080/v1/tft/nlu/stream \
		-H "Content-Type: application/json" \
		-d '{"input":"剑魔打工强吗"}' \
		--no-buffer

# ── 代码质量 ──────────────────────────────────────────────────────────────────

.PHONY: fmt
fmt: ## 格式化所有 Go 代码
	$(GOFMT) -w .
	@echo "✅ 格式化完成"

.PHONY: vet
vet: ## 运行 go vet 静态检查
	$(GOVET) ./...
	@echo "✅ vet 检查通过"

.PHONY: lint
lint: ## 运行 golangci-lint（需要先安装）
	$(GOLINT) run ./...

.PHONY: tidy
tidy: ## 整理 go.mod 和 go.sum
	go mod tidy
	@echo "✅ go mod tidy 完成"

.PHONY: check
check: fmt vet tidy ## 提交前检查（fmt + vet + tidy）
	@echo "✅ 所有检查通过"

# ── 依赖 ──────────────────────────────────────────────────────────────────────

.PHONY: deps
deps: ## 安装 Go 依赖
	go mod download
	@echo "✅ Go 依赖安装完成"

.PHONY: deps-py
deps-py: ## 安装 Python 爬虫依赖
	$(PYTHON) -m pip install requests
	@echo "✅ Python 依赖安装完成"

.PHONY: deps-all
deps-all: deps deps-py ## 安装所有依赖（Go + Python）

.PHONY: install-lint
install-lint: ## 安装 golangci-lint
	go install github.com/golangci/golangci-lint/cmd/golangci-lint@latest
	@echo "✅ golangci-lint 安装完成"

# ── 清理 ──────────────────────────────────────────────────────────────────────

.PHONY: clean
clean: ## 清理编译产物
	@rm -rf $(BUILD_DIR)
	@echo "✅ 清理完成"

.PHONY: clean-data
clean-data: ## 清理爬取的数据文件（谨慎使用）
	@rm -f $(METADATA_DIR)/comps_for_agent.json \
	        $(METADATA_DIR)/items_priority.json \
	        $(METADATA_DIR)/localization.json \
	        $(METADATA_DIR)/comps_full.json \
	        $(METADATA_DIR)/comps_full_cn.json \
	        $(METADATA_DIR)/items_priority_cn.json
	@echo "✅ 数据文件已清理"

.PHONY: clean-all
clean-all: clean clean-data ## 清理所有产物（含数据文件）

# ── 完整工作流 ─────────────────────────────────────────────────────────────────

.PHONY: setup
setup: deps-all data ## 首次初始化（安装依赖 + 拉取数据）
	@echo ""
	@echo "🎉 初始化完成！接下来："
	@echo "   1. 配置环境变量（LLM_PROVIDER / OPENAI_API_KEY 等）"
	@echo "   2. 运行 make run 启动服务"
	@echo "   3. 运行 make test-api 验证接口"

.PHONY: ci
ci: deps check test ## CI 流水线（依赖 + 检查 + 测试）
