package rexade

import "embed"

// Assets bundles the Rex Lua plugin, status hook, agent skill, and default team template
// so rex-ade binaries are self-contained.
//
//go:embed init.lua lua/actions.lua lua/status_hook.lua skill/SKILL.md templates/default-team.md
var Assets embed.FS
