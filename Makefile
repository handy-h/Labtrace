# LabTrace Makefile
# =================
# 请在项目根目录执行。stop/clean 只操作本目录下的 PID 文件与已知产物，
# 且 kill 前会校验目标进程确实是 labtrace，避免误杀 PID 复用的无关进程。

APP_NAME    := labtrace
PID_FILE    := .labtrace.pid
GO          := go

# 读取配置：环境变量优先，其次 .env（取最后一行，处理引号/空格/CRLF），最后默认值。
# 与应用本身（godotenv 不覆盖环境变量）的优先级一致。
define env_or_dotenv
$(shell if [ -n "$$$(1)" ]; then printf %s "$$$(1)"; elif [ -f .env ]; then v=$$(sed -n 's/^$(1)[[:space:]]*=[[:space:]]*//p' .env | tail -n 1 | tr -d '\r' | sed -e 's/[[:space:]]*$$//' -e 's/^"\(.*\)"$$/\1/' -e "s/^'\(.*\)'$$/\1/"); if [ -n "$$v" ]; then printf %s "$$v"; else printf %s '$(2)'; fi; else printf %s '$(2)'; fi)
endef
HOST        := $(call env_or_dotenv,HOST,127.0.0.1)
PORT        := $(call env_or_dotenv,PORT,8080)
DB_PATH     := $(call env_or_dotenv,DB_PATH,data/labtrace.db)

VERSION     := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
BUILD_TIME  := $(shell date -u '+%Y-%m-%dT%H:%M:%SZ' 2>/dev/null || echo unknown)
LDFLAGS     := -s -w -X main.version=$(VERSION) -X main.buildTime=$(BUILD_TIME)

GREEN       := \033[0;32m
YELLOW      := \033[0;33m
RED         := \033[0;31m
CYAN        := \033[0;36m
RESET       := \033[0m

.PHONY: build dev run stop clean clean-cache rebuild restart test lint audit help

# 共用 shell 函数（每个目标以 bash -c 注入）：
# - read_pid: 校验 PID 文件内容为纯数字且 >1，否则输出空
# - is_labtrace: 校验 PID 对应进程的命令名/首参数 basename 为 labtrace
# - port_listen_pids: 只列出 LISTEN 状态占用 $(PORT) 的 PID
# - wait_ready: 等进程存活且端口可连（最多约 10 秒），进程先退出则打印日志尾部
define COMMON_SH
read_pid() { \
	if [ -f "$(PID_FILE)" ]; then \
		p=$$(tr -d "[:space:]" < "$(PID_FILE)"); \
		case "$$p" in ""|*[!0-9]*) echo "" ;; *) if [ "$$p" -gt 1 ]; then echo "$$p"; else echo ""; fi ;; esac; \
	fi; \
}; \
is_labtrace() { \
	pid="$$1"; \
	[ -n "$$pid" ] || return 1; \
	kill -0 "$$pid" 2>/dev/null || return 1; \
	comm=$$(ps -p "$$pid" -o comm= 2>/dev/null | sed "s/^[[:space:]]*//"); \
	args=$$(ps -p "$$pid" -o args= 2>/dev/null | sed "s/^[[:space:]]*//"); \
	first=$$(printf %s "$$args" | cut -d" " -f1); \
	case "$$(basename "$$comm" 2>/dev/null)" in labtrace|labtrace.exe) return 0 ;; esac; \
	case "$$(basename "$$first" 2>/dev/null)" in labtrace|labtrace.exe) return 0 ;; esac; \
	return 1; \
}; \
proc_desc() { ps -p "$$1" -o pid=,comm=,args= 2>/dev/null | sed "s/^[[:space:]]*//"; }; \
port_listen_pids() { \
	if command -v ss >/dev/null 2>&1; then \
		ss -tlnp "sport = :$(PORT)" 2>/dev/null | sed -n "s/.*pid=\([0-9][0-9]*\).*/\1/p" | sort -u; \
	elif command -v lsof >/dev/null 2>&1; then \
		lsof -nP -iTCP:$(PORT) -sTCP:LISTEN -t 2>/dev/null | sort -u; \
	fi; \
}; \
wait_ready() { \
	pid="$$1"; log="$$2"; check_host="$(HOST)"; \
	case "$$check_host" in 0.0.0.0|::) check_host=127.0.0.1 ;; esac; \
	i=0; \
	while [ $$i -lt 50 ]; do \
		if ! kill -0 "$$pid" 2>/dev/null; then \
			printf "$(RED)[start]$(RESET) 进程已退出，最近日志如下:\n"; \
			[ -n "$$log" ] && [ -f "$$log" ] && tail -n 20 "$$log"; \
			return 1; \
		fi; \
		if (exec 3<>"/dev/tcp/$$check_host/$(PORT)") 2>/dev/null; then exec 3>&- 3<&-; return 0; fi; \
		i=$$((i+1)); sleep 0.2; \
	done; \
	printf "$(RED)[start]$(RESET) 进程存活但端口 $(PORT) 在 10 秒内未就绪，请检查日志: $$log\n"; \
	return 1; \
}
endef

help: ## 显示帮助信息
	@printf "$(CYAN)LabTrace Makefile$(RESET)\n"
	@printf "==================\n\n"
	@printf "$(GREEN)Usage:$(RESET) make <target>\n\n"
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  $(GREEN)%-12s$(RESET) %s\n", $$1, $$2}'
	@printf "\n当前配置: HOST=$(HOST) PORT=$(PORT) DB_PATH=$(DB_PATH)\n"

build: ## 编译生成可执行二进制文件
	@printf "$(CYAN)[build]$(RESET) 编译 $(APP_NAME)...\n"
	@$(GO) vet ./...
	@CGO_ENABLED=1 $(GO) build -ldflags "$(LDFLAGS)" -o $(APP_NAME) .
	@printf "$(GREEN)[build]$(RESET) 编译完成: ./$(APP_NAME) (version: $(VERSION))\n"

dev: ## 开发者模式运行（日志追加到 dev.log，超 5MB 自动轮转一份）
	@bash -c '$(COMMON_SH); \
	if [ -f "$(PID_FILE)" ]; then \
		printf "$(YELLOW)[dev]$(RESET) 检测到 PID 文件，尝试先停止旧进程...\n"; \
		$(MAKE) --no-print-directory stop || exit 1; \
	fi; \
	if ! [ -x "./$(APP_NAME)" ]; then \
		printf "$(YELLOW)[dev]$(RESET) 二进制文件不存在，先编译...\n"; \
		$(MAKE) --no-print-directory build || exit 1; \
	fi; \
	if [ -f dev.log ] && [ "$$(wc -c < dev.log)" -gt 5242880 ]; then mv -f dev.log dev.log.1; fi; \
	printf "$(CYAN)[dev]$(RESET) 以开发者模式启动 http://$(HOST):$(PORT) ...\n"; \
	GIN_MODE=debug ./$(APP_NAME) >> dev.log 2>&1 & \
	DEV_PID=$$!; \
	echo $$DEV_PID > "$(PID_FILE)"; \
	if wait_ready $$DEV_PID dev.log; then \
		printf "$(GREEN)[dev]$(RESET) 已启动 (PID: $$DEV_PID, http://$(HOST):$(PORT), 日志: dev.log)\n"; \
	else \
		rm -f "$(PID_FILE)"; exit 1; \
	fi'

run: ## 生产模式运行（日志追加到 labtrace.log）
	@bash -c '$(COMMON_SH); \
	if [ -f "$(PID_FILE)" ]; then \
		printf "$(YELLOW)[run]$(RESET) 检测到 PID 文件，尝试先停止旧进程...\n"; \
		$(MAKE) --no-print-directory stop || exit 1; \
	fi; \
	if ! [ -x "./$(APP_NAME)" ]; then \
		printf "$(YELLOW)[run]$(RESET) 二进制文件不存在，先编译...\n"; \
		$(MAKE) --no-print-directory build || exit 1; \
	fi; \
	printf "$(CYAN)[run]$(RESET) 以生产模式启动 http://$(HOST):$(PORT) ...\n"; \
	GIN_MODE=release ./$(APP_NAME) >> labtrace.log 2>&1 & \
	RUN_PID=$$!; \
	echo $$RUN_PID > "$(PID_FILE)"; \
	if wait_ready $$RUN_PID labtrace.log; then \
		printf "$(GREEN)[run]$(RESET) 已启动 (PID: $$RUN_PID, http://$(HOST):$(PORT), 日志: labtrace.log)\n"; \
	else \
		rm -f "$(PID_FILE)"; exit 1; \
	fi'

stop: ## 优雅关闭应用（校验进程身份；FORCE=1 时强杀占用端口的 labtrace 进程）
	@bash -c '$(COMMON_SH); \
	printf "$(CYAN)[stop]$(RESET) 正在停止...\n"; \
	if [ -f "$(PID_FILE)" ]; then \
		PID=$$(read_pid); \
		if [ -z "$$PID" ]; then \
			printf "$(YELLOW)[stop]$(RESET) PID 文件内容无效，已清理（未发送任何信号）\n"; \
			rm -f "$(PID_FILE)"; \
		elif ! kill -0 $$PID 2>/dev/null; then \
			printf "$(YELLOW)[stop]$(RESET) PID $$PID 已不存在，清理 PID 文件\n"; \
			rm -f "$(PID_FILE)"; \
		elif ! is_labtrace $$PID; then \
			printf "$(RED)[stop]$(RESET) PID $$PID 不是 labtrace 进程，拒绝发送信号: %s\n" "$$(proc_desc $$PID)"; \
			printf "$(YELLOW)[stop]$(RESET) PID 文件可能已过期；确认无误后可手动删除 $(PID_FILE)\n"; \
			exit 1; \
		else \
			kill -15 $$PID; \
			printf "$(GREEN)[stop]$(RESET) 已发送 SIGTERM 到进程 $$PID\n"; \
			i=0; \
			while [ $$i -lt 5 ] && kill -0 $$PID 2>/dev/null; do i=$$((i+1)); sleep 1; done; \
			if kill -0 $$PID 2>/dev/null; then \
				if is_labtrace $$PID; then \
					printf "$(YELLOW)[stop]$(RESET) 进程未在 5 秒内退出，发送 SIGKILL\n"; \
					kill -9 $$PID 2>/dev/null; \
				else \
					printf "$(RED)[stop]$(RESET) PID $$PID 身份已变化，拒绝 SIGKILL\n"; exit 1; \
				fi; \
			else \
				printf "$(GREEN)[stop]$(RESET) 进程已退出\n"; \
			fi; \
			rm -f "$(PID_FILE)"; \
		fi; \
	else \
		printf "$(YELLOW)[stop]$(RESET) 未找到 PID 文件\n"; \
	fi; \
	PIDS=$$(port_listen_pids); \
	if [ -n "$$PIDS" ]; then \
		printf "\n$(RED)[stop]$(RESET) 端口 $(PORT) 仍被以下 LISTEN 进程占用:\n"; \
		for p in $$PIDS; do printf "  %s\n" "$$(proc_desc $$p)"; done; \
		if [ "$(FORCE)" = "1" ]; then \
			for p in $$PIDS; do \
				if is_labtrace $$p; then \
					kill -9 $$p 2>/dev/null; \
					printf "$(GREEN)[stop]$(RESET) 已强制终止 labtrace 进程 $$p\n"; \
				else \
					printf "$(RED)[stop]$(RESET) 进程 $$p 不是 labtrace，即使 FORCE=1 也拒绝强杀，请手动处理\n"; \
				fi; \
			done; \
		else \
			printf "$(YELLOW)[stop]$(RESET) 已跳过；确认是 labtrace 残留进程可用 make stop FORCE=1\n"; \
		fi; \
	fi'

test: ## 运行单元测试
	@printf "$(CYAN)[test]$(RESET) 运行测试...\n"
	@$(GO) test -v ./...
	@printf "$(GREEN)[test]$(RESET) 测试完成\n"

lint: ## 代码静态检查（go vet + gofmt）
	@printf "$(CYAN)[lint]$(RESET) 运行 go vet...\n"
	@$(GO) vet ./...
	@bash -c 'unformatted=$$(gofmt -l .); if [ -n "$$unformatted" ]; then printf "$(RED)[lint]$(RESET) 以下文件未 gofmt:\n%s\n" "$$unformatted"; exit 1; fi'
	@printf "$(GREEN)[lint]$(RESET) 检查完成\n"

audit: ## 映射一致性审计（只读，数据库路径取 DB_PATH 配置）
	@printf "$(CYAN)[audit]$(RESET) 审计 report_items 与匹配规则的一致性 (DB: $(DB_PATH))...\n"
	@CGO_ENABLED=1 $(GO) run ./cmd/audit -db "$(DB_PATH)"

clean: ## 清理本目录构建产物与日志（保留 data/；运行中拒绝执行）
	@bash -c '$(COMMON_SH); \
	PID=$$(read_pid); \
	if [ -n "$$PID" ] && is_labtrace $$PID; then \
		printf "$(RED)[clean]$(RESET) labtrace 正在运行 (PID: $$PID)，请先 make stop 再 clean\n"; \
		exit 1; \
	fi; \
	printf "$(CYAN)[clean]$(RESET) 清理本目录构建产物...\n"; \
	rm -f ./$(APP_NAME) ./dev.log ./dev.log.1 ./labtrace.log ./*.out ./*.test "$(PID_FILE)"; \
	if [ -d ./tmp ]; then rm -rf ./tmp; fi; \
	printf "$(GREEN)[clean]$(RESET) 已清理（保留 ./data 目录；Go 缓存未清，需要时用 make clean-cache）\n"'

clean-cache: ## 清理整个 Go 构建/测试缓存（影响所有 Go 项目，慎用）
	@printf "$(YELLOW)[clean-cache]$(RESET) 清理 Go 缓存（影响本机所有 Go 项目）...\n"
	@$(GO) clean -cache -testcache
	@printf "$(GREEN)[clean-cache]$(RESET) Go 缓存已清理\n"

rebuild: ## 先清理再编译（顺序执行）
	@$(MAKE) --no-print-directory clean
	@$(MAKE) --no-print-directory build

restart: ## 先停止再启动（顺序执行）
	@$(MAKE) --no-print-directory stop
	@$(MAKE) --no-print-directory run
