.PHONY: ui-check proto dev-server dev-web dev-agent build-server build-agent build-agents build-web build clean install install-agent test lint format format-check help install-hooks setup-agents start stop

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo "dev")
BUILD_TIME ?= $(shell date -u '+%Y-%m-%d_%H:%M:%S')
LDFLAGS := -trimpath -ldflags "-s -w -X main.version=$(VERSION) -X main.buildTime=$(BUILD_TIME)"

# Colors for output
GREEN := \033[0;32m
NC := \033[0m

help: ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | sort | awk 'BEGIN {FS = ":.*?## "}; {printf "$(GREEN)%-15s$(NC) %s\n", $$1, $$2}'

# Development
dev-server: ## Run backend in development mode (project-local data, port 1234)
	cd server && \
	  GLOSKI_DATA_DIR=$(CURDIR)/data \
	  GLOSKI_LOG_LEVEL=debug \
	  go run $(LDFLAGS) ./cmd/gloski -port 1234

start: ## Run the single binary (dashboard + agents embedded)
	@mkdir -p $(CURDIR)/data
	@if [ -f $(CURDIR)/data/master.pid ] && kill -0 "$$(cat $(CURDIR)/data/master.pid)" 2>/dev/null; then \
	  echo "master already running (pid $$(cat $(CURDIR)/data/master.pid))"; \
	  exit 0; \
	fi
	nohup $(CURDIR)/bin/gloski -data $(CURDIR)/data -port 1234 >> $(CURDIR)/data/master.log 2>&1 & echo $$! > $(CURDIR)/data/master.pid
	@sleep 2
	@curl -fsS http://127.0.0.1:1234/api/health >/dev/null && echo "master running on http://127.0.0.1:1234 (data: $(CURDIR)/data)" || (echo "master did not answer; see $(CURDIR)/data/master.log" && tail -20 $(CURDIR)/data/master.log && exit 1)

stop: ## Stop the master started by make start
	@if [ -f $(CURDIR)/data/master.pid ]; then \
	  pid=$$(cat $(CURDIR)/data/master.pid); \
	  kill $$pid 2>/dev/null && echo "stopped master (pid $$pid)" || echo "master not running"; \
	  rm -f $(CURDIR)/data/master.pid; \
	else \
	  pkill -x gloski 2>/dev/null && echo "stopped gloski" || echo "no master pid file; nothing to stop"; \
	fi

dev-web: ## Run frontend in development mode
	cd web && bun run dev

dev-agent: ## Run the device agent in development mode (requires master URL)
	cd server && GLOSKI_LOG_LEVEL=debug go run $(LDFLAGS) ./cmd/gloski-agent

dev: ## Run both backend and frontend (requires tmux)
	@tmux new-session -d -s gloski 'make dev-server' \; split-window -h 'make dev-web' \; attach

# Build
AGENT_BUILDS := server/internal/agentdist/builds
WEB_EMBED := server/internal/webui/dist
# No build time here: an agent updates itself whenever its binary differs from
# the master's copy, so identical source must give an identical binary.
AGENT_LDFLAGS := -trimpath -ldflags "-s -w -X main.version=$(VERSION)"

build-agents: ## Build the agents the master hands to devices (amd64, arm64, arm)
	cd server && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build $(AGENT_LDFLAGS) -o ../$(AGENT_BUILDS)/gloski-agent-linux-amd64 ./cmd/gloski-agent
	cd server && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build $(AGENT_LDFLAGS) -o ../$(AGENT_BUILDS)/gloski-agent-linux-arm64 ./cmd/gloski-agent
	cd server && CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=6 go build $(AGENT_LDFLAGS) -o ../$(AGENT_BUILDS)/gloski-agent-linux-arm ./cmd/gloski-agent
	@# Stored gzipped in the master binary (agentdist decompresses on install):
	@gzip -9 -f $(AGENT_BUILDS)/gloski-agent-linux-amd64 $(AGENT_BUILDS)/gloski-agent-linux-arm64 $(AGENT_BUILDS)/gloski-agent-linux-arm
	@echo "$(GREEN)Built agents for amd64, arm64 and arm$(NC)"

build-server: build-agents ## Build master binary (agents and dashboard are embedded)
	@mkdir -p bin
	cd server && CGO_ENABLED=0 go build $(LDFLAGS) -o ../bin/gloski ./cmd/gloski
	@echo "$(GREEN)Built bin/gloski$(NC)"

build-agent: ## Build a standalone agent binary for this machine
	@mkdir -p bin
	cd server && CGO_ENABLED=0 go build $(LDFLAGS) -o ../bin/gloski-agent ./cmd/gloski-agent
	@echo "$(GREEN)Built bin/gloski-agent$(NC)"

build-web: ## Build the frontend and copy it into the master for embedding
	cd web && bun run build
	@mkdir -p $(WEB_EMBED)
	@find $(WEB_EMBED) -mindepth 1 -maxdepth 1 ! -name .gitkeep -exec rm -rf {} +
	@cp -r web/dist/. $(WEB_EMBED)/
	@# Stored gzipped in the binary (spa.go decompresses or serves as-is):
	@find $(WEB_EMBED)/assets -type f -size +64k -exec gzip -9 {} +
	@echo "$(GREEN)Built web/dist and copied it into $(WEB_EMBED)$(NC)"

build: build-web build-server ## Build the single master binary (dashboard + agents embedded)
	@echo "$(GREEN)Built bin/gloski with the dashboard inside$(NC)"

# Installation
install: build ## Install the master to ~/.local/bin
	cp bin/gloski ~/.local/bin/
	@echo "$(GREEN)Installed to ~/.local/bin/gloski$(NC)"

install-agent: build-agent ## Install only the device agent binary
	cp bin/gloski-agent ~/.local/bin/
	@echo "$(GREEN)Installed to ~/.local/bin/gloski-agent$(NC)"

install-hooks: ## Enable the checked-in pre-commit review hook for this clone
	@sh scripts/install-git-hooks.sh

setup-agents: ## Wire the committed .agents/ sources into the harnesses on this machine
	@sh scripts/setup-agents.sh

install-service: build ## Install the master as a systemd user service
	$(CURDIR)/bin/gloski service install -data $(CURDIR)/data

proto: ## Regenerate gRPC code from agent.proto
	cd server && protoc --go_out=. --go_opt=paths=source_relative --go-grpc_out=. --go-grpc_opt=paths=source_relative proto/agentv1/agent.proto

# Testing
test: ## Run tests
	cd server && go test -v ./...

ui-check: ## Walk every dashboard page at desktop and phone size against a scratch master (run `make build` first)
	./scripts/ui-check.sh

test-coverage: ## Run tests with coverage
	cd server && go test -coverprofile=coverage.out ./...
	cd server && go tool cover -html=coverage.out -o coverage.html

lint: ## Run linters
	cd server && golangci-lint run ./...
	cd web && bun run lint

format: ## Format all code (Go and TypeScript)
	cd server && go fmt ./...
	cd web && bun run format
	@echo "$(GREEN)Formatted all files$(NC)"

format-check: ## Check code formatting without making changes
	cd server && test -z "$$(gofmt -l .)" || (gofmt -l . && exit 1)
	cd web && bun run format:check

clean: ## Clean build artifacts
	rm -rf bin/ web/dist/ server/coverage.out server/coverage.html $(AGENT_BUILDS)/gloski-agent-*
	@find $(WEB_EMBED) -mindepth 1 -maxdepth 1 ! -name .gitkeep -exec rm -rf {} +
