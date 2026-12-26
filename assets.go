package rexade

import "embed"

// Assets bundles the Rex Lua plugin and agent skill
// so rex-ade binaries are self-contained.
//
//go:embed init.lua lua/actions.lua lua/switcher.lua skill/SKILL.md
var Assets embed.FS
