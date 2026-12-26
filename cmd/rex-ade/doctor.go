package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/smarticen/rex-ade/internal/atomicfile"
	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/terminal"
)

func cmdDoctor(paths config.Paths, reg *config.HarnessRegistry, args []string) {
	fs := flag.NewFlagSet("doctor", flag.ExitOnError)
	asJSON := fs.Bool("json", false, "output as JSON")
	initCfg := fs.Bool("write-harnesses", false, "write default harnesses.toml if missing")
	parseFlags(fs, args)
	if fs.NArg() > 0 {
		fatal(fmt.Errorf("unexpected %s argument %q", fs.Name(), fs.Arg(0)))
	}

	if *initCfg {
		written, err := atomicfile.Create(paths.HarnessesCfg, []byte(config.DefaultHarnessesTOML()))
		if err != nil {
			fatal(err)
		}
		if written {
			if c := tty(os.Stderr); c != nil {
				c.notice(terminal.Good, "Created", paths.HarnessesCfg)
			} else {
				fmt.Fprintf(os.Stderr, "Wrote %s\n", paths.HarnessesCfg)
			}
		}
	}

	statuses := reg.DetectAll()
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(statuses)
		return
	}

	rexPath, lookupErr := exec.LookPath(rex.NewCLIClient().Bin)
	if c := tty(os.Stdout); c != nil {
		if lookupErr != nil {
			rexPath = ""
		}
		c.doctor(paths, rexPath, statuses)
		return
	}
	fmt.Printf("Config dir : %s\n", paths.ConfigDir)
	fmt.Printf("State dir  : %s\n", paths.StateDir)
	if lookupErr == nil {
		fmt.Printf("Rex CLI    : [INSTALLED] %s\n\n", rexPath)
	} else {
		fmt.Printf("Rex CLI    : [NOT FOUND] install Rex and ensure 'rex' is on PATH\n\n")
	}

	fmt.Printf("%-12s %-18s %-12s %s\n", "HARNESS", "DISPLAY NAME", "STATUS", "PATH / HINT")
	for _, st := range statuses {
		status := "NOT FOUND"
		detail := st.Harness.InstallHint
		if st.Installed {
			status = "INSTALLED"
			detail = st.BinPath
		}
		fmt.Printf("%-12s %-18s %-12s %s\n", st.Harness.Name, st.Harness.DisplayName, status, detail)
	}
}

func (c *console) doctor(paths config.Paths, rexPath string, statuses []config.HarnessStatus) {
	if rexPath != "" {
		c.heading("Rex CLI", rexPath)
	} else {
		c.notice(terminal.Bad, "Rex missing", "Install Rex and add rex to PATH")
	}
	for _, onPath := range []bool{true, false} {
		first := true
		for _, s := range statuses {
			if s.Installed != onPath {
				continue
			}
			if first {
				if onPath {
					c.section("Installed")
				} else {
					c.section("Not found")
				}
				first = false
			}
			name := s.Harness.Name
			label := "  " + c.ink(terminal.Text, name)
			if display := s.Harness.DisplayName; display != "" && !strings.EqualFold(display, name) {
				extra := c.ink(terminal.Muted, " ("+display+")")
				if terminal.Width(label+extra) <= c.width {
					label += extra
				}
			}
			detail := s.Harness.InstallHint
			if onPath {
				detail = s.BinPath
			} else if strings.HasPrefix(detail, "Install ") {
				// Explanations wrap at words. Keep install commands copyable.
				c.description(label, detail, 28)
				continue
			}
			if terminal.Width(detail)+28 <= c.width {
				label = terminal.PadRight(label, 26)
			}
			c.pair(label, c.ink(terminal.Subtle, detail))
		}
	}
	if paths.ConfigDir != "" || paths.StateDir != "" {
		c.section("Directories")
		c.field("Config", paths.ConfigDir)
		c.field("State", paths.StateDir)
	}
}
