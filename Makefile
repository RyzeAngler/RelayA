GO ?= go
GOPROXY ?= https://goproxy.cn,direct

RELAYA_DB ?= ./var/relaya.db
RELAYA_IPC ?= ./var/relaya.sock
RELAYA_DATA_DIR ?= ./var/data
RELAYA_FILE_DIR ?= ./var/files
RELAYA_HTTP ?= 127.0.0.1:9090
RELAYA_NAME ?= RelayA
RELAYA_EXTRA_ARGS ?=
RELAYA_MAC_ARCHES ?= arm64,x64
RELAYA_WINDOWS_ARCH ?= x64
NPM ?= npm

.PHONY: deps backend mcp test build frontend-deps desktop-deps package-mac package-windows package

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
		-name "$(RELAYA_NAME)" $(RELAYA_EXTRA_ARGS)

mcp:
	GOPROXY="$(GOPROXY)" $(GO) run ./src/backend/cmd/relay-mcp -ipc "$(RELAYA_IPC)"

test:
	GOPROXY="$(GOPROXY)" $(GO) test ./...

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
