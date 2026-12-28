package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/smarticen/rex-ade/internal/board"
	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/rex"
)

func cmdBoard(client rex.Client, paths config.Paths, reg *config.HarnessRegistry, args []string) {
	fs := flag.NewFlagSet("board", flag.ExitOnError)
	sessionID := fs.String("session", "", "Rex session ID")
	windowID := fs.String("window", "", "Rex window/tab ID")
	blockID := fs.String("block", "", "Rex block ID providing session/window/cwd defaults")
	root := fs.String("root", "", "project root directory")
	teamFile := fs.String("team-file", "", "optional explicit team.md path")
	sidebar := fs.Bool("sidebar", false, "use the compact, single-column layout")
	once := fs.Bool("once", false, "render once and exit")
	asJSON := fs.Bool("json", false, "output snapshot as JSON")
	noColor := fs.Bool("no-color", false, "disable ANSI colors")
	width := fs.Int("width", 0, "override output width in columns")
	height := fs.Int("height", 0, "override output height in rows")
	interval := fs.Duration("interval", 3*time.Second, "refresh polling interval")
	parseFlags(fs, args)
	if fs.NArg() > 0 {
		fatal(fmt.Errorf("unexpected %s argument %q", fs.Name(), fs.Arg(0)))
	}

	if *width < 0 || *height < 0 || *interval <= 0 {
		fatal(fmt.Errorf("board dimensions must be non-negative and interval positive"))
	}
	source := *blockID
	if source == "" && (*sessionID == "" || *windowID == "") {
		source = os.Getenv("REX_BLOCK")
	}
	o, err := resolveOrigin(client, paths, source, *sessionID, *windowID, *root)
	if err != nil {
		fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var onManage func() error
	if o.SessionID != "" && o.WindowID != "" {
		onManage = func() error {
			return openManagerLayer(client, manageOptions{SessionID: o.SessionID, WindowID: o.WindowID, Root: o.Root, Quiet: true, StateDir: paths.StateDir, ConfigDir: paths.ConfigDir})
		}
	}
	if err := board.Run(ctx, board.RunOptions{
		In: os.Stdin, OnManage: onManage,
		Collect: board.CollectOptions{
			Paths:     paths,
			BlockID:   os.Getenv("REX_BLOCK"),
			Registry:  reg,
			Client:    client,
			Root:      o.Root,
			SessionID: o.SessionID,
			WindowID:  o.WindowID,
			TeamFile:  *teamFile,
			TaskSlug:  os.Getenv("REX_ADE_TASK"),
		},
		Out:      os.Stdout,
		Once:     *once,
		Sidebar:  *sidebar,
		JSON:     *asJSON,
		NoColor:  *noColor,
		Width:    *width,
		Height:   *height,
		Interval: *interval,
	}); err != nil {
		fatal(err)
	}
}
