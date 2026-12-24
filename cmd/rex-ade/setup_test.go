package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/smarticen/rex-ade/internal/config"
)

func TestSetupFreshIdempotentAndPreservesInit(t *testing.T) {
	tmp := t.TempDir()
	paths := config.NewPaths(filepath.Join(tmp, "ade-cfg"), filepath.Join(tmp, "ade-state"))
	rexDir := filepath.Join(tmp, "rex-cfg")

	res, err := runSetup(paths, SetupOptions{RexConfigDir: rexDir})
	if err != nil {
		t.Fatal(err)
	}
	if !res.RexInitUpdated {
		t.Fatalf("expected Rex init.lua to be created/updated on first run")
	}
	for _, p := range []string{
		res.SkillFile,
		res.StatusHookFile,
		filepath.Join(res.PluginDir, "init.lua"),
		filepath.Join(res.PluginDir, "lua", "actions.lua"),
		filepath.Join(res.PluginDir, "lua", "status_hook.lua"),
	} {
		if info, err := os.Stat(p); err != nil || info.Size() == 0 {
			t.Fatalf("expected non-empty file %s, err=%v", p, err)
		}
	}

	// Second run must be idempotent.
	res2, err := runSetup(paths, SetupOptions{RexConfigDir: rexDir})
	if err != nil {
		t.Fatal(err)
	}
	if res2.RexInitUpdated {
		t.Fatalf("expected idempotent setup not to rewrite init.lua")
	}
	data, err := os.ReadFile(res.RexInitFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(data), "plugins.rex-ade") != 1 {
		t.Fatalf("expected single require line, got:\n%s", string(data))
	}

	// Existing user config is preserved when appending.
	rexDir2 := filepath.Join(tmp, "rex-cfg-2")
	if err := os.MkdirAll(rexDir2, 0o755); err != nil {
		t.Fatal(err)
	}
	init2 := filepath.Join(rexDir2, "init.lua")
	if err := os.WriteFile(init2, []byte("-- my custom config\nlocal foo = 1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runSetup(paths, SetupOptions{RexConfigDir: rexDir2}); err != nil {
		t.Fatal(err)
	}
	got2, _ := os.ReadFile(init2)
	if !strings.Contains(string(got2), "-- my custom config\nlocal foo = 1\n\n") || !strings.Contains(string(got2), rexRequireLine) {
		t.Fatalf("expected custom config preserved, got:\n%s", string(got2))
	}

	// --no-rex-config skips init.lua.
	rexDir3 := filepath.Join(tmp, "rex-cfg-3")
	if res3, err := runSetup(paths, SetupOptions{RexConfigDir: rexDir3, NoRexConfig: true}); err != nil || res3.RexInitUpdated {
		t.Fatalf("expected no init update with NoRexConfig, res=%+v err=%v", res3, err)
	}
	if _, err := os.Stat(filepath.Join(rexDir3, "init.lua")); !os.IsNotExist(err) {
		t.Fatalf("expected init.lua not to be created with NoRexConfig")
	}
}

func TestEnsureRuntimeAssetsNonDestructive(t *testing.T) {
	tmp := t.TempDir()
	paths := config.NewPaths(filepath.Join(tmp, "cfg"), filepath.Join(tmp, "state"))
	if err := ensureRuntimeAssets(paths); err != nil {
		t.Fatal(err)
	}
	custom := "custom skill content\n"
	if err := os.WriteFile(paths.SkillFile, []byte(custom), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ensureRuntimeAssets(paths); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(paths.SkillFile)
	if string(got) != custom {
		t.Fatalf("expected existing SKILL.md to be preserved, got %q", string(got))
	}
}
