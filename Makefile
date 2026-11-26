GO ?= go
GOPROXY ?= https://goproxy.cn,direct

RELAYA_DB ?= ./var/relaya.db
RELAYA_IPC ?= ./var/relaya.sock
RELAYA_DATA_DIR ?= ./var/data
RELAYA_FILE_DIR ?= ./var/files
RELAYA_HTTP ?= 127.0.0.1:9090
RELAYA_API_TOKEN ?= relaya-development-token
RELAYA_ALLOWED_ORIGIN ?= http://localhost:5173
RELAYA_NAME ?= RelayA
RELAYA_EXTRA_ARGS ?=
RELAYA_MAC_ARCHES ?= arm64,x64
RELAYA_WINDOWS_ARCH ?= x64
NPM ?= npm
NODE ?= node

.PHONY: deps backend mcp test test-go test-frontend test-desktop test-scripts fmt-check lint build frontend-deps desktop-deps package-mac package-windows package codex-plugin

deps:
	GOPROXY="$(GOPROXY)" $(GO) mod download

backend:
	mkdir -p "$(RELAYA_DATA_DIR)" "$(RELAYA_FILE_DIR)"
	GOPROXY="$(GOPROXY)" $(GO) run ./src/backend/cmd/relay-hub \
		-db "$(RELAYA_DB)" \
		-ipc "$(RELAYA_IPC)" \
		-data-dir "$(RELAYA_DATA_DIR)" \
		-file-dir "$(RELAYA_FILE_DIR)" \
		-http "$(RELAYA_HTTP)" \
		-api-token "$(RELAYA_API_TOKEN)" \
		-allowed-origin "$(RELAYA_ALLOWED_ORIGIN)" \
		-name "$(RELAYA_NAME)" $(RELAYA_EXTRA_ARGS)

mcp:
	GOPROXY="$(GOPROXY)" $(GO) run ./src/backend/cmd/relay-mcp -ipc "$(RELAYA_IPC)"

test-go:
	GOPROXY="$(GOPROXY)" $(GO) test -race ./... -count=1

test-frontend:
	$(NPM) --prefix src/frontend test

test-desktop:
	$(NPM) --prefix desktop test

test-scripts:
	$(NODE) --test tests/scripts/*.test.mjs

test: test-go test-frontend test-desktop test-scripts

fmt-check:
	@unformatted=$$(gofmt -l src tests); \
	if [ -n "$$unformatted" ]; then \
		echo "Unformatted Go files:"; \
		echo "$$unformatted"; \
		exit 1; \
	fi
	$(NPM) --prefix src/frontend run format:check

lint: fmt-check
	GOPROXY="$(GOPROXY)" $(GO) vet ./...
	@if command -v golangci-lint >/dev/null 2>&1; then \
		golangci-lint run ./...; \
	else \
		echo "golangci-lint not installed; ran go vet instead"; \
	fi
	./src/frontend/node_modules/.bin/tsc -p src/frontend/tsconfig.test.json --noEmit

build:
	mkdir -p ./bin
	GOPROXY="$(GOPROXY)" $(GO) build -o ./bin/relay-hub ./src/backend/cmd/relay-hub
	GOPROXY="$(GOPROXY)" $(GO) build -o ./bin/relay-mcp ./src/backend/cmd/relay-mcp

frontend-deps:
	$(NPM) --prefix src/frontend ci

desktop-deps:
	$(NPM) --prefix desktop ci

package-mac: frontend-deps desktop-deps
	$(NPM) --prefix desktop run package -- --platform mac --arch "$(RELAYA_MAC_ARCHES)"

package-windows: frontend-deps desktop-deps
	$(NPM) --prefix desktop run package -- --platform windows --arch "$(RELAYA_WINDOWS_ARCH)"

package: package-mac

codex-plugin:
	$(NODE) scripts/package-codex-plugin.mjs
