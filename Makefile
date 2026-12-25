BINARY := rex-ade
PREFIX ?= $(HOME)/.local/bin
REX_PLUGIN_DIR ?= $(HOME)/.config/rex/plugins/rex-ade
ADE_CONFIG_DIR ?= $(HOME)/.config/rex-ade

.PHONY: build test install install-plugin clean lua-check

build:
	go build -o bin/$(BINARY) ./cmd/rex-ade

test:
	go test -v ./...

lua-check:
	luac5.1 -p init.lua lua/actions.lua lua/status_hook.lua

install: build
	mkdir -p $(PREFIX)
	cp bin/$(BINARY) $(PREFIX)/$(BINARY).tmp
	chmod 755 $(PREFIX)/$(BINARY).tmp
	mv -f $(PREFIX)/$(BINARY).tmp $(PREFIX)/$(BINARY)
	@echo "Installed $(BINARY) to $(PREFIX)/$(BINARY)"

install-plugin: install
	mkdir -p $(REX_PLUGIN_DIR)/lua $(ADE_CONFIG_DIR)
	cp init.lua $(REX_PLUGIN_DIR)/init.lua
	cp lua/*.lua $(REX_PLUGIN_DIR)/lua/
	cp lua/status_hook.lua $(ADE_CONFIG_DIR)/status_hook.lua
	cp skill/SKILL.md $(ADE_CONFIG_DIR)/SKILL.md
	@echo "Installed Rex Lua plugin to $(REX_PLUGIN_DIR)"
	@echo "Installed SKILL.md to $(ADE_CONFIG_DIR)/SKILL.md"
	@echo "Add 'require(\"plugins.rex-ade\").setup({})' to ~/.config/rex/init.lua and run 'rex config reload'"

clean:
	rm -rf bin
