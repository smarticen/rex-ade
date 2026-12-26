BINARY := rex-ade
LUA ?= $(shell command -v lua5.1 || command -v luajit || command -v lua)
PREFIX ?= $(HOME)/.local/bin
REX_PLUGIN_DIR ?= $(HOME)/.config/rex/plugins/rex-ade
ADE_CONFIG_DIR ?= $(HOME)/.config/rex-ade

.PHONY: build test check install install-plugin clean lua-check rex-smoke install-smoke

build:
	go build -o bin/$(BINARY) ./cmd/rex-ade

test:
	go test -v ./...

lua-check:
	@test -n "$(LUA)" || { echo "Set LUA to a Lua interpreter" >&2; exit 1; }
	"$(LUA)" scripts/test-actions.lua

check: lua-check
	@test -z "$$(gofmt -l assets*.go cmd internal)" || { gofmt -l assets*.go cmd internal; exit 1; }
	go mod verify
	go mod tidy -diff
	go vet ./...
	go test -race ./...

install-smoke:
	./scripts/test-install.sh

rex-smoke:
	./scripts/smoke-rex.sh

install: build
	mkdir -p "$(PREFIX)"
	@set -e; test ! -d "$(PREFIX)/$(BINARY)"; \
	tmp=$$(mktemp "$(PREFIX)/.$(BINARY).XXXXXXXX"); \
	trap 'rm -f "$$tmp"' EXIT; \
	cp "bin/$(BINARY)" "$$tmp"; chmod 755 "$$tmp"; \
	mv -f "$$tmp" "$(PREFIX)/$(BINARY)"
	@echo "Installed $(BINARY) to $(PREFIX)/$(BINARY)"

install-plugin: install
	mkdir -p "$(REX_PLUGIN_DIR)/lua" "$(ADE_CONFIG_DIR)"
	cp init.lua "$(REX_PLUGIN_DIR)/init.lua"
	cp lua/actions.lua lua/switcher.lua "$(REX_PLUGIN_DIR)/lua/"
	cp skill/SKILL.md "$(ADE_CONFIG_DIR)/SKILL.md"
	@echo "Installed Rex Lua plugin to $(REX_PLUGIN_DIR)"
	@echo "Installed SKILL.md to $(ADE_CONFIG_DIR)/SKILL.md"
	@echo "Add 'require(\"plugins.rex-ade\").setup({})' to ~/.config/rex/init.lua and run 'rex config reload'"

clean:
	rm -rf bin
