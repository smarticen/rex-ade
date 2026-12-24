package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	rexade "github.com/smarticen/rex-ade"
	"github.com/smarticen/rex-ade/internal/config"
)

const (
	rexRequireLine   = `require("plugins.rex-ade").setup({})`
	rexRequireMarker = `-- Added by rex-ade setup`
)

// SetupOptions controls where Rex plugin files and init.lua are configured.
type SetupOptions struct {
	RexConfigDir string
	NoRexConfig  bool
}

// SetupResult reports paths written and actions taken by setup.
type SetupResult struct {
	SkillFile      string
	StatusHookFile string
	PluginDir      string
	RexInitFile    string
	RexInitUpdated bool
	RexReloaded    bool
}

func defaultRexConfigDir() (string, error) {
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "rex"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "rex"), nil
}

// ensureRuntimeAssets writes SKILL.md and status_hook.lua into paths.ConfigDir if absent,
// allowing standalone binaries to run without a separate install step.
func ensureRuntimeAssets(paths config.Paths) error {
	if err := os.MkdirAll(paths.ConfigDir, 0o755); err != nil {
		return err
	}
	targets := []struct {
		src string
		dst string
	}{
		{src: "skill/SKILL.md", dst: paths.SkillFile},
		{src: "lua/status_hook.lua", dst: filepath.Join(paths.ConfigDir, "status_hook.lua")},
	}
	for _, t := range targets {
		if _, err := os.Stat(t.dst); err == nil {
			continue
		} else if !os.IsNotExist(err) {
			return err
		}
		data, err := rexade.Assets.ReadFile(t.src)
		if err != nil {
			return fmt.Errorf("read embedded %s: %w", t.src, err)
		}
		if err := os.WriteFile(t.dst, data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func writeEmbeddedFile(src, dst string) error {
	data, err := rexade.Assets.ReadFile(src)
	if err != nil {
		return fmt.Errorf("read embedded %s: %w", src, err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

func runSetup(paths config.Paths, opts SetupOptions) (SetupResult, error) {
	rexDir := opts.RexConfigDir
	if rexDir == "" {
		var err error
		rexDir, err = defaultRexConfigDir()
		if err != nil {
			return SetupResult{}, err
		}
	}
	res := SetupResult{
		SkillFile:      paths.SkillFile,
		StatusHookFile: filepath.Join(paths.ConfigDir, "status_hook.lua"),
		PluginDir:      filepath.Join(rexDir, "plugins", "rex-ade"),
		RexInitFile:    filepath.Join(rexDir, "init.lua"),
	}

	if err := writeEmbeddedFile("skill/SKILL.md", res.SkillFile); err != nil {
		return res, err
	}
	if err := writeEmbeddedFile("lua/status_hook.lua", res.StatusHookFile); err != nil {
		return res, err
	}
	for _, rel := range []string{"init.lua", "lua/actions.lua", "lua/status_hook.lua"} {
		if err := writeEmbeddedFile(rel, filepath.Join(res.PluginDir, filepath.FromSlash(rel))); err != nil {
			return res, err
		}
	}

	if !opts.NoRexConfig {
		updated, err := ensureRexInitRequire(res.RexInitFile)
		if err != nil {
			return res, err
		}
		res.RexInitUpdated = updated
		if _, err := exec.LookPath("rex"); err == nil {
			if err := exec.Command("rex", "config", "reload").Run(); err == nil {
				res.RexReloaded = true
			}
		}
	}
	return res, nil
}

func ensureRexInitRequire(initPath string) (bool, error) {
	if err := os.MkdirAll(filepath.Dir(initPath), 0o755); err != nil {
		return false, err
	}
	existing, err := os.ReadFile(initPath)
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	content := string(existing)
	if strings.Contains(content, "plugins.rex-ade") {
		return false, nil
	}
	var sb strings.Builder
	if len(content) > 0 {
		sb.WriteString(content)
		if !strings.HasSuffix(content, "\n") {
			sb.WriteByte('\n')
		}
		sb.WriteByte('\n')
	}
	sb.WriteString(rexRequireMarker + "\n")
	sb.WriteString(rexRequireLine + "\n")
	tmp := initPath + ".tmp"
	if err := os.WriteFile(tmp, []byte(sb.String()), 0o644); err != nil {
		return false, err
	}
	if err := os.Rename(tmp, initPath); err != nil {
		return false, err
	}
	return true, nil
}
