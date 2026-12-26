package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	rexade "github.com/smarticen/rex-ade"
	"github.com/smarticen/rex-ade/internal/atomicfile"
	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/terminal"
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
	PluginDir      string
	RexInitFile    string
	RexInitUpdated bool
	RexReloaded    bool
	ReloadErr      error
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

// ensureRuntimeAssets bootstraps standalone binaries without replacing an edited Skill.
func ensureRuntimeAssets(paths config.Paths) error {
	data, err := rexade.Assets.ReadFile("skill/SKILL.md")
	if err != nil {
		return err
	}
	_, err = atomicfile.Create(paths.SkillFile, data)
	return err
}

func writeEmbeddedFile(src, dst string) error {
	data, err := rexade.Assets.ReadFile(src)
	if err != nil {
		return fmt.Errorf("read embedded %s: %w", src, err)
	}
	return atomicfile.Replace(dst, data)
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
		SkillFile:   paths.SkillFile,
		PluginDir:   filepath.Join(rexDir, "plugins", "rex-ade"),
		RexInitFile: filepath.Join(rexDir, "init.lua"),
	}

	unlock, err := state.LockOperation(paths.ConfigDir, "setup")
	if err != nil {
		return res, err
	}
	defer unlock()
	if err := writeEmbeddedFile("skill/SKILL.md", res.SkillFile); err != nil {
		return res, err
	}
	for _, rel := range []string{"lua/switcher.lua", "lua/actions.lua", "init.lua"} {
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
		if opts.RexConfigDir == "" {
			res.ReloadErr = rex.NewCLIClient().ReloadConfig()
			res.RexReloaded = res.ReloadErr == nil
		}
	}
	return res, nil
}

func ensureRexInitRequire(initPath string) (bool, error) {
	existing, err := os.ReadFile(initPath)
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	content := string(existing)
	insert, err := pluginInsertion(content)
	if err != nil {
		return false, fmt.Errorf("inspect %s: %w", initPath, err)
	}
	if insert < 0 {
		return false, nil // preserve custom setup
	}
	eol := "\n"
	if strings.Contains(content, "\r\n") {
		eol = "\r\n"
	}
	prefix := content[:insert]
	if prefix != "" {
		if !strings.HasSuffix(prefix, "\n") {
			prefix += eol
		}
		prefix += eol
	}
	updated := prefix + rexRequireMarker + eol + rexRequireLine + eol + content[insert:]
	if err := atomicfile.Replace(initPath, []byte(updated)); err != nil {
		return false, err
	}
	return true, nil
}

func cmdSetup(paths config.Paths, args []string) {
	fs := flag.NewFlagSet("setup", flag.ExitOnError)
	rexConfigDir := fs.String("rex-config-dir", "", "Rex config directory (defaults to ~/.config/rex)")
	noRexConfig := fs.Bool("no-rex-config", false, "do not modify Rex init.lua or reload Rex")
	parseFlags(fs, args)
	if fs.NArg() != 0 {
		fatal(fmt.Errorf("unexpected setup argument %q", fs.Arg(0)))
	}

	res, err := runSetup(paths, SetupOptions{
		RexConfigDir: *rexConfigDir,
		NoRexConfig:  *noRexConfig,
	})
	if err != nil {
		fatal(err)
	}
	if c := tty(os.Stdout); c != nil {
		c.heading("Installed", "")
		c.field("Skill", res.SkillFile)
		c.field("Plugin", res.PluginDir)
		if !*noRexConfig {
			label := "Unchanged"
			if res.RexInitUpdated {
				label = "Updated"
			}
			c.field(label, res.RexInitFile)
			if res.RexReloaded {
				c.notice(terminal.Good, "Reloaded", "Rex configuration")
			}
		}
	} else {
		fmt.Printf("Installed SKILL.md     : %s\n", res.SkillFile)
		fmt.Printf("Installed Rex plugin   : %s\n", res.PluginDir)
		if !*noRexConfig {
			if res.RexInitUpdated {
				fmt.Printf("Updated Rex init.lua   : %s\n", res.RexInitFile)
			} else {
				fmt.Printf("Rex init.lua unchanged : %s (already configured)\n", res.RexInitFile)
			}
			if res.RexReloaded {
				fmt.Println("Reloaded Rex config.")
			}
		}
	}
	if res.ReloadErr != nil {
		if c := tty(os.Stderr); c != nil {
			c.notice(terminal.Warn, "Rex reload failed", res.ReloadErr.Error())
			c.field("Retry", "rex config reload")
		} else {
			fmt.Fprintf(os.Stderr, "Rex config reload failed (%s). Retry with rex config reload.\n", terminal.PlainText(res.ReloadErr.Error()))
		}
	}
}
