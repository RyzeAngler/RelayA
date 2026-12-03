GO ?= go
GOPROXY ?= https://goproxy.cn,direct

SUXUAN_DB ?= ./var/hub.db
SUXUAN_IPC ?= ./var/hub.sock
SUXUAN_DATA_DIR ?= ./var/data
SUXUAN_FILE_DIR ?= ./var/files
SUXUAN_HTTP ?= 127.0.0.1:9090
SUXUAN_API_TOKEN ?= suxuan-development-token
SUXUAN_ALLOWED_ORIGIN ?= http://localhost:5173
SUXUAN_STUDIO_DB ?= ./var/studio.db
SUXUAN_STUDIO_IPC ?= ./var/studio.sock
SUXUAN_STUDIO_HTTP ?= 127.0.0.1:9091
SUXUAN_STUDIO_API_TOKEN ?= suxuan-studio-development-token
SUXUAN_NAME ?= Suxuan
SUXUAN_EXTRA_ARGS ?=
SUXUAN_MAC_ARCHES ?= arm64,x64
SUXUAN_WINDOWS_ARCH ?= x64
NPM ?= npm
NODE ?= node

.PHONY: deps backend studio mcp studio-mcp test test-go test-frontend test-desktop test-scripts fmt-check lint build frontend-deps desktop-deps package-mac package-windows package codex-plugin

deps:
	GOPROXY="$(GOPROXY)" $(GO) mod download

backend:
	mkdir -p "$(SUXUAN_DATA_DIR)" "$(SUXUAN_FILE_DIR)"
	SUXUAN_API_TOKEN="$(SUXUAN_API_TOKEN)" GOPROXY="$(GOPROXY)" $(GO) run ./src/backend/cmd/suxuan-hub \
		-db "$(SUXUAN_DB)" \
		-ipc "$(SUXUAN_IPC)" \
		-data-dir "$(SUXUAN_DATA_DIR)" \
		-file-dir "$(SUXUAN_FILE_DIR)" \
		-http "$(SUXUAN_HTTP)" \
		-allowed-origin "$(SUXUAN_ALLOWED_ORIGIN)" \
		-name "$(SUXUAN_NAME)" $(SUXUAN_EXTRA_ARGS)

studio:
	mkdir -p ./var
	SUXUAN_STUDIO_API_TOKEN="$(SUXUAN_STUDIO_API_TOKEN)" GOPROXY="$(GOPROXY)" $(GO) run ./src/backend/cmd/suxuan-studio \
		-db "$(SUXUAN_STUDIO_DB)" \
		-ipc "$(SUXUAN_STUDIO_IPC)" \
		-http "$(SUXUAN_STUDIO_HTTP)" \
		-allowed-origin "$(SUXUAN_ALLOWED_ORIGIN)"

mcp:
	GOPROXY="$(GOPROXY)" $(GO) run ./src/backend/cmd/suxuan-mcp -ipc "$(SUXUAN_IPC)"

studio-mcp:
	GOPROXY="$(GOPROXY)" $(GO) run ./src/backend/cmd/suxuan-studio-mcp -ipc "$(abspath $(SUXUAN_STUDIO_IPC))"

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
	GOPROXY="$(GOPROXY)" $(GO) build -o ./bin/suxuan-hub ./src/backend/cmd/suxuan-hub
	GOPROXY="$(GOPROXY)" $(GO) build -o ./bin/suxuan-mcp ./src/backend/cmd/suxuan-mcp
	GOPROXY="$(GOPROXY)" $(GO) build -o ./bin/suxuan-studio ./src/backend/cmd/suxuan-studio
	GOPROXY="$(GOPROXY)" $(GO) build -o ./bin/suxuan-studio-mcp ./src/backend/cmd/suxuan-studio-mcp

frontend-deps:
	$(NPM) --prefix src/frontend ci

desktop-deps:
	$(NPM) --prefix desktop ci

package-mac: frontend-deps desktop-deps
	$(NPM) --prefix desktop run package -- --platform mac --arch "$(SUXUAN_MAC_ARCHES)"

package-windows: frontend-deps desktop-deps
	$(NPM) --prefix desktop run package -- --platform windows --arch "$(SUXUAN_WINDOWS_ARCH)"

package: package-mac

codex-plugin:
	$(NODE) scripts/package-codex-plugin.mjs
