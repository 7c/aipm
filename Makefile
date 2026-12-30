# AIPM — quick actions. Run `make` to see them.

SHELL := /bin/bash
.DEFAULT_GOAL := help

# go.mod names the Go that builds this. An installed Go that is older fetches that one by itself, once
# (unless GOTOOLCHAIN=local forbids it: then install the newer one).
export GOFLAGS := -mod=mod -buildvcs=false

# The number stands in the file VERSION; scripts/version.sh says which version this build is.
VERSION ?= $(shell ./scripts/version.sh)
BIN     := bin/aipm
ADDR    ?= 127.0.0.1:7717
URL     := http://$(ADDR)
PIDFILE := .aipm.pid
EMBED   := internal/webui/dist
OAPI    := go run github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@v2.6.0
TODAY   := $(shell date +%Y%m%d)

# Colours
B := \033[1m
C := \033[36m
G := \033[32m
Y := \033[1;33m
M := \033[1;35m
R := \033[31m
N := \033[0m

define say
	@printf "$(M)▸$(N) $(B)%s$(N)\n" $(1)
endef

# A fresh machine does not have every tool: $(call need,<command>,<where to get it>) stops with
# the name of the missing one.
need = command -v $(1) >/dev/null || { printf "  $(R)%s is missing$(N), and make %s needs it%s\n" "$(1)" "$@" "$(if $(2), ($(2)))" >&2; exit 1; }
need_web = [ -d web/node_modules ] || { printf "  $(R)web/node_modules is missing$(N): run make deps first\n" >&2; exit 1; }
GET_GO   := https://go.dev/dl
GET_NODE := https://nodejs.org

##@ Help

.PHONY: help
help: ## Show this help
	@printf "\n  $(M)AIPM$(N)  project management between agent sessions and one human\n"
	@awk 'BEGIN {FS = ":.*##"} \
		/^##@/ { printf "\n$(Y)%s$(N)\n", substr($$0, 5) } \
		/^[a-zA-Z0-9_-]+:.*##/ { printf "  $(C)%-18s$(N) %s\n", $$1, $$2 }' $(MAKEFILE_LIST)
	@printf "\n  $(B)Typical:$(N) make build && make start && make open\n\n"

##@ Setup

.PHONY: deps
deps: ## Download Go modules and install web dependencies
	@$(call need,go,$(GET_GO))
	@$(call need,npm,$(GET_NODE))
	$(call say,"Go modules")
	@go mod download
	$(call say,"Web dependencies")
	@cd web && npm install --no-audit --no-fund

.PHONY: gen
gen: ## Regenerate Go API code and TypeScript types from api/openapi.yaml and api/vault.yaml
	@$(call need,go,$(GET_GO))
	$(call say,"Go server and client and types")
	@$(OAPI) -config api/oapi-codegen.yaml api/openapi.yaml
	@$(OAPI) -config api/vault-codegen.yaml api/vault.yaml
	$(call say,"TypeScript types")
	@if [ -d web/node_modules ]; then cd web && npm run --silent gen; else printf "  $(Y)skipped$(N): run make deps first\n"; fi

##@ Build

.PHONY: web
web: ## Build the web UI and place it where the binary embeds it
	@$(call need,npm,$(GET_NODE))
	$(call say,"Web UI")
	@[ -d web/node_modules ] || (cd web && npm install --no-audit --no-fund)
	@cd web && npm run --silent build
	@rm -rf $(EMBED) && mkdir -p $(EMBED) && cp -R web/dist/. $(EMBED)/ && touch $(EMBED)/.placeholder
	@printf "  $(G)embedded$(N) %s\n" "$$(du -sh $(EMBED) | cut -f1)"

.PHONY: go-build
go-build: ## Build the binary with whatever UI is already embedded
	@$(call need,go,$(GET_GO))
	$(call say,"Binary $(BIN)")
	@mkdir -p bin $(EMBED) && touch $(EMBED)/.placeholder
	@# Built beside the target and renamed over it: a server running from $(BIN) keeps its own copy
	@# (macOS kills a process whose executable is rewritten in place). Restart it to run the new one.
	@# Without cgo the binary needs no C library, so it can be copied to any machine of its kind.
	@CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o $(BIN).new ./cmd/aipm && mv -f $(BIN).new $(BIN)
	@printf "  $(G)built$(N) %s (%s)\n" "$(BIN)" "$$(du -h $(BIN) | cut -f1)"

.PHONY: build
build: web go-build ## Build the self-contained binary (bin/aipm) with the UI inside

.PHONY: version
version: ## Say which version a build from here is
	@echo "$(VERSION)"

.PHONY: bump
bump: ## Start the way to the next version: make bump TO=0.2.0
	@$(call need,node,$(GET_NODE))
	@node scripts/bump.mjs "$(TO)"

.PHONY: notices
notices: ## Collect the licences of all libraries in the binary (THIRD_PARTY_NOTICES.md)
	@$(call need,node,$(GET_NODE))
	@$(call need,go,$(GET_GO))
	@$(call need_web)
	@node scripts/notices.mjs

.PHONY: clean
clean: ## Remove build output
	@rm -rf bin web/dist $(EMBED) && mkdir -p $(EMBED) && touch $(EMBED)/.placeholder
	@printf "  $(G)clean$(N)\n"

##@ Run

.PHONY: serve
serve: go-build ## Run the server in the foreground (audit logs in ./logs)
	@$(BIN) serve --addr $(ADDR)

.PHONY: start
start: go-build ## Start the server in the background
	@if [ -f $(PIDFILE) ] && kill -0 "$$(cat $(PIDFILE))" 2>/dev/null; then printf "  $(Y)already running$(N) pid %s\n" "$$(cat $(PIDFILE))"; \
	else $(call need,curl); mkdir -p logs; nohup $(BIN) serve --addr $(ADDR) > logs/server.out 2>&1 & echo $$! > $(PIDFILE); sleep 1; \
	  if curl -fsS $(URL)/api/v1/health >/dev/null; then printf "  $(G)running$(N) %s (pid %s)\n" "$(URL)" "$$(cat $(PIDFILE))"; \
	  else printf "  $(R)failed$(N), see logs/server.out\n"; exit 1; fi; fi

.PHONY: stop
stop: ## Stop the background server
	@if [ -f $(PIDFILE) ] && kill "$$(cat $(PIDFILE))" 2>/dev/null; then printf "  $(G)stopped$(N)\n"; else printf "  $(Y)not running$(N)\n"; fi; rm -f $(PIDFILE)

.PHONY: restart
restart: stop start ## Restart the background server

.PHONY: status
status: ## Show whether the server is up and what it tracks
	@$(call need,curl)
	@if curl -fsS $(URL)/api/v1/health >/dev/null 2>&1; then printf "  $(G)up$(N) %s\n" "$(URL)"; \
	  $(call need,jq); \
	  curl -fsS $(URL)/api/v1/overview | jq -r '.projects[] | "  \(.handle)  \(.name)  [\(.attention)]  \(.progress.done)/\(.progress.total)  \(.now // "")"'; \
	else printf "  $(R)down$(N) %s\n" "$(URL)"; fi

.PHONY: open
open: ## Open the web UI in the browser
	@# macOS has open, a Linux desktop has xdg-open, a server has neither.
	@if command -v open >/dev/null; then open $(URL); \
	elif command -v xdg-open >/dev/null; then xdg-open $(URL); \
	else printf "  Open %s in a browser.\n" "$(URL)"; fi

.PHONY: dev
dev: go-build ## Run the server plus the Vite dev server with hot reload
	@$(call need,npm,$(GET_NODE))
	@$(call need_web)
	@trap 'kill 0' EXIT; $(BIN) serve --addr $(ADDR) --dev-origin http://localhost:5173 --dev-origin http://127.0.0.1:5173 & (cd web && npm run dev)

.PHONY: service-install
service-install: go-build ## Keep the server running in the background, across logins
	@$(BIN) service install --addr $(ADDR)

.PHONY: service-uninstall
service-uninstall: ## Remove the background service
	@$(BIN) service uninstall

.PHONY: service-status
service-status: ## Is the background service installed and answering
	@$(BIN) service status --addr $(ADDR) || true

##@ Test

.PHONY: test
test: test-go test-web test-e2e-client ## Go tests, web unit tests and the browser client's tests

.PHONY: test-go
test-go: ## Go tests with the race detector (needs a C compiler, except on macOS)
	@$(call need,go,$(GET_GO))
	@[ "$$(go env GOOS)" = darwin ] || [ "$$(go env CGO_ENABLED)" = 1 ] || { \
	  printf "  $(R)cgo is off$(N): the race detector needs it, with a C compiler (gcc or clang) and without CGO_ENABLED=0. Without them, run go test ./...\n" >&2; exit 1; }
	$(call say,"Go tests")
	@mkdir -p $(EMBED) && touch $(EMBED)/.placeholder
	@# The two largest packages take nearly ten minutes with the race detector on a machine that is
	@# busy with other work, and ten minutes is where go test gives up by itself.
	@go test -race -count=1 -timeout 30m ./...

.PHONY: test-web
test-web: ## Web unit tests (Vitest)
	@$(call need,npm,$(GET_NODE))
	@$(call need_web)
	$(call say,"Web unit tests")
	@cd web && npm test --silent

.PHONY: test-e2e-client
test-e2e-client: ## Unit tests of the WebDriver client the Firefox and Safari runs use
	@$(call need,node,$(GET_NODE))
	$(call say,"WebDriver client tests")
	@node --test e2e/wd.test.mjs

.PHONY: test-mysql
test-mysql: ## The vault's MySQL driver against real MariaDB and MySQL servers in containers (needs docker)
	@scripts/test-mysql.sh

.PHONY: test-postgres
test-postgres: ## The vault's PostgreSQL driver against real servers of version 14 and 19 in containers (needs docker)
	@scripts/test-postgres.sh

.PHONY: test-redis
test-redis: ## The vault's Redis driver against real Redis and Valkey servers in containers (needs docker)
	@scripts/test-redis.sh

.PHONY: test-rabbitmq
test-rabbitmq: build ## The example of a driver of one's own against real RabbitMQ servers in containers (needs docker and python3)
	@scripts/test-rabbitmq.sh

.PHONY: test-ssh
test-ssh: ## The vault's SSH driver against real Linux servers in containers (needs docker)
	@scripts/test-ssh.sh

.PHONY: e2e
e2e: build ## Real-browser tests against bin/aipm, desktop and phone (Chrome)
	$(call say,"Real-browser tests")
	@./e2e/run.sh && ./e2e/vault.sh

.PHONY: e2e-firefox
e2e-firefox: build ## The same real-browser tests in Firefox (needs geckodriver)
	$(call say,"Real-browser tests in Firefox")
	@AIPM_E2E_BROWSER=firefox ./e2e/run.sh && AIPM_E2E_BROWSER=firefox ./e2e/vault.sh

.PHONY: e2e-safari
e2e-safari: build ## The same real-browser tests in Safari (needs Allow remote automation)
	$(call say,"Real-browser tests in Safari")
	@AIPM_E2E_BROWSER=safari ./e2e/run.sh

.PHONY: e2e-all
e2e-all: e2e e2e-firefox e2e-safari ## The real-browser tests in Chrome, Firefox and Safari

.PHONY: e2e-live
e2e-live: ## Test an installed server through its real address: make e2e-live URL=https://aipm.example.net
	$(if $(filter command,$(firstword $(origin URL))),,$(error say which server: make e2e-live URL=https://aipm.example.net))
	$(call say,"Tests through $(URL)")
	@./e2e/live.sh "$(URL)"

.PHONY: vet
vet: ## Static checks for the Go code
	@$(call need,go,$(GET_GO))
	@go vet ./... && printf "  $(G)vet ok$(N)\n"

.PHONY: cover
cover: ## Go test coverage summary
	@$(call need,go,$(GET_GO))
	@go test -count=1 -coverprofile=/tmp/aipm.cover ./internal/... >/dev/null && go tool cover -func=/tmp/aipm.cover | tail -1

.PHONY: check
check: vet test e2e ## Everything that must pass before work counts as done

##@ Agents

.PHONY: install-claude
install-claude: go-build ## Install hooks, MCP entry and skill into Claude Code
	@$(BIN) install claude

.PHONY: install-codex
install-codex: go-build ## Install hooks, MCP entry and skill into Codex
	@$(BIN) install codex

.PHONY: uninstall-claude
uninstall-claude: go-build ## Remove the hooks, MCP entry and skill from Claude Code
	@$(BIN) uninstall claude

.PHONY: uninstall-codex
uninstall-codex: go-build ## Remove the hooks, MCP entry and skill from Codex
	@$(BIN) uninstall codex

.PHONY: brief
brief: ## Show what AIPM knows about this project (what an agent sees)
	@$(BIN) status

##@ Docs

.PHONY: screenshots
screenshots: build ## Retake the README screenshots (assets/screenshots) from a demo server
	$(call say,"Screenshots")
	@./scripts/screenshots.sh

##@ Logs

.PHONY: audit
audit: ## Follow today's audit log
	@$(call need,jq)
	@tail -n 20 -f logs/audit-$(TODAY).jsonl | jq -c '{ts: .ts[11:19], kind, actor, what: (.summary // "\(.method // "") \(.path // "")"), status}'

.PHONY: audit-human
audit-human: ## Today's actions by the human (answers, notes)
	@$(call need,jq)
	@jq -c 'select(.actor == "human" and .kind == "http" and .method != "GET") | {ts: .ts[11:19], path, request}' logs/audit-$(TODAY).jsonl

.PHONY: audit-errors
audit-errors: ## Today's failed requests
	@$(call need,jq)
	@jq -c 'select(.kind == "http" and (.status // 0) >= 400) | {ts: .ts[11:19], actor, method, path, status, response}' logs/audit-$(TODAY).jsonl

.PHONY: audit-files
audit-files: ## List audit files (7 days are kept)
	@ls -lh logs/audit-*.jsonl 2>/dev/null || printf "  $(Y)no audit files yet$(N)\n"
