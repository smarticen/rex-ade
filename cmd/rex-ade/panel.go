package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/layout"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/terminal"
	"github.com/smarticen/rex-ade/internal/tui"
)

const (
	managerPaneLabel = "ADE · Task Explorer"
	managerBoundsX   = 0.08
	managerBoundsY   = 0.06
	managerBoundsW   = 0.84
	managerBoundsH   = 0.88
)

type manageOptions struct {
	SessionID string
	WindowID  string
	BlockID   string
	Root      string
	Tab       string
	Scope     string
	Reveal    string
	StateDir  string
	ConfigDir string
	Quiet     bool
	RootSet   bool // --root was explicitly supplied
}

func cmdManage(client rex.Client, sched *layout.Scheduler, paths config.Paths, args []string) {
	fs := flag.NewFlagSet("manage", flag.ExitOnError)
	sessionFlag := fs.String("session", "", "Rex session ID")
	windowFlag := fs.String("window", "", "Rex window/tab ID")
	blockFlag := fs.String("block", "", "source Rex pane")
	inside := fs.Bool("inside", false, "open Task Explorer in this terminal")
	tabFlag := fs.String("tab", "", "initial row focus: tasks|projects")
	scopeFlag := fs.String("scope", "", "initial task scope: all|active|closed|here")
	rootFlag := fs.String("root", "", "project root used for the Here scope")
	reveal := fs.String("reveal", "", "select task:ID or project:KEY in the tree")
	parseFlags(fs, args)

	opts := manageOptions{
		SessionID: *sessionFlag,
		WindowID:  *windowFlag,
		BlockID:   *blockFlag,
		Root:      *rootFlag,
		RootSet:   *rootFlag != "",
		Tab:       *tabFlag,
		Scope:     *scopeFlag,
		Reveal:    *reveal,
		StateDir:  paths.StateDir,
		ConfigDir: paths.ConfigDir,
	}
	if fs.NArg() > 0 {
		fatal(fmt.Errorf("unexpected manager argument %q", fs.Arg(0)))
	}
	if err := opts.validate(); err != nil {
		fatal(err)
	}
	if *inside {
		if err := runManagerTUI(sched, paths, opts); err != nil {
			fatal(err)
		}
		return
	}
	if opts.BlockID == "" {
		opts.BlockID = os.Getenv("REX_BLOCK")
	}
	o, err := resolveOrigin(client, paths, opts.BlockID, opts.SessionID, opts.WindowID, opts.Root)
	if err != nil {
		fatal(err)
	}
	opts.SessionID, opts.WindowID, opts.Root = o.SessionID, o.WindowID, o.Root
	if opts.SessionID == "" {
		if err := runManagerTUI(sched, paths, opts); err != nil {
			fatal(err)
		}
		return
	}
	if err := openManagerLayer(client, opts); err != nil {
		if !tui.IsTerminal(os.Stdin) || !tui.IsTerminal(os.Stdout) {
			fatal(err)
		}
		if err := runManagerTUI(sched, paths, opts); err != nil {
			fatal(err)
		}
	}
}

// resolveManagerRoot normalizes the project root used for the This Dir scope.
func resolveManagerRoot(opts *manageOptions) {
	if opts.Root == "" {
		if dir := os.Getenv("REX_ADE_ROOT"); dir != "" {
			opts.Root = dir
		} else if cwd, err := os.Getwd(); err == nil {
			opts.Root = cwd
		}
	}
	if opts.Root != "" {
		if root, err := config.ResolveProjectRoot(opts.Root); err == nil && root != "" {
			opts.Root = root
		}
	}
}

func openManagerLayer(client rex.Client, opts manageOptions) error {
	resolveManagerRoot(&opts)
	if opts.StateDir != "" {
		unlock, err := state.LockOperation(opts.StateDir, "manager")
		if err != nil {
			return err
		}
		defer unlock()
	}
	layers, err := client.ListFloatingLayers(opts.SessionID, opts.WindowID)
	if err != nil {
		return err
	}
	for _, layer := range layers {
		if opts.WindowID == "" && layer.InactiveWindow {
			continue
		}
		for _, block := range layer.Blocks {
			if block.Label != managerPaneLabel && block.Label != "ade-manager" {
				continue
			}
			if layer.Minimized {
				if err := client.SetLayerState(opts.SessionID, layer.LayerID, "normal", true); err != nil {
					return err
				}
			} else {
				if err := client.RaiseLayer(opts.SessionID, layer.LayerID); err != nil {
					return err
				}
				if err := client.FocusBlock(opts.SessionID, block.ID); err != nil {
					return err
				}
			}
			if opts.StateDir != "" && (opts.Tab != "" || opts.Scope != "" || opts.Reveal != "" || opts.RootSet) {
				if err := opts.requestNavigation(block.ID); err != nil {
					return err
				}
			}
			if !opts.Quiet {
				if c := tty(os.Stdout); c != nil {
					c.notice(terminal.Good, "Focused", "Task Explorer")
				} else {
					fmt.Printf("Focused manager pane %s\n", block.ID)
				}
			}
			return nil
		}
	}

	binary, err := os.Executable()
	if err != nil || binary == "" {
		binary = "rex-ade"
	}
	command := []string{binary, "manage", "--inside"}
	if opts.Root != "" {
		command = append(command, "--root", opts.Root)
	}
	if opts.Tab != "" {
		command = append(command, "--tab", opts.Tab)
	}
	if opts.Scope != "" {
		command = append(command, "--scope", opts.Scope)
	}
	if opts.Reveal != "" {
		command = append(command, "--reveal", opts.Reveal)
	}
	env := map[string]string{}
	terminal.ForwardTheme(env)
	for _, key := range []string{"REX_ADE_STATE_DIR", "REX_ADE_CONFIG_DIR", "REX_CLIENT"} {
		if value := os.Getenv(key); value != "" {
			env[key] = value
		}
	}
	if opts.ConfigDir != "" {
		env["REX_ADE_CONFIG_DIR"] = opts.ConfigDir
	}
	if opts.StateDir != "" {
		env["REX_ADE_STATE_DIR"] = opts.StateDir
	}
	layer, err := client.CreateLayer(rex.LayerRequest{
		SessionID: opts.SessionID,
		WindowID:  opts.WindowID,
		Bounds:    [4]float64{managerBoundsX, managerBoundsY, managerBoundsW, managerBoundsH},
		Label:     managerPaneLabel,
		Cwd:       opts.Root,
		Command:   command,
		Env:       env,
		Focus:     true,
	})
	if err != nil {
		return err
	}
	blockID := ""
	if len(layer.BlockIDs) > 0 {
		blockID = layer.BlockIDs[0]
	}
	if !opts.Quiet {
		if c := tty(os.Stdout); c != nil {
			c.notice(terminal.Good, "Opened", "Task Explorer")
		} else {
			fmt.Printf("Opened manager pane %s (%s)\n", blockID, layer.ID)
		}
	}
	return nil
}

// maybeOpenManager opens the floating manager when running inside an interactive Rex pane.
func maybeOpenManager(sched *layout.Scheduler, opts manageOptions) bool {
	if !tui.IsTerminal(os.Stdin) || !tui.IsTerminal(os.Stdout) {
		return false
	}
	return openManagerFromContext(sched, opts)
}

// openManagerFromContext opens or focuses the floating manager for the current block,
// returning false so callers can fall back to their inline UI when a floating layer
// cannot be used (older Rex, no Rex block, or layer API failure).
func openManagerFromContext(sched *layout.Scheduler, opts manageOptions) bool {
	if opts.BlockID == "" {
		opts.BlockID = os.Getenv("REX_BLOCK")
	}
	if opts.BlockID == "" {
		return false
	}
	o, err := resolveOrigin(sched.Client, sched.Paths, opts.BlockID, opts.SessionID, opts.WindowID, opts.Root)
	if err != nil || o.SessionID == "" {
		return false
	}
	opts.SessionID, opts.WindowID, opts.Root = o.SessionID, o.WindowID, o.Root
	opts.StateDir, opts.ConfigDir = sched.Paths.StateDir, sched.Paths.ConfigDir
	if err := openManagerLayer(sched.Client, opts); err != nil {
		if c := tty(os.Stderr); c != nil {
			c.notice(terminal.Warn, "Task Explorer unavailable", err.Error())
		} else {
			fmt.Fprintf(os.Stderr, "rex-ade: floating manager unavailable: %v\n", err)
		}
		return false
	}
	return true
}

func (opts manageOptions) validate() error {
	if opts.Reveal != "" {
		kind, id, _ := strings.Cut(opts.Reveal, ":")
		if (kind != "task" && kind != "project") || strings.TrimSpace(id) == "" || opts.Tab != "" || opts.Scope != "" {
			return fmt.Errorf("expected --reveal task:ID or project:KEY without --tab or --scope")
		}
	}
	switch strings.ToLower(strings.TrimSpace(opts.Tab)) {
	case "", "tasks", "projects":
	default:
		return fmt.Errorf("unknown manager tab %q", opts.Tab)
	}
	switch strings.ToLower(strings.TrimSpace(opts.Scope)) {
	case "", "all", "active", "closed", "here", "dir":
	default:
		return fmt.Errorf("unknown manager scope %q", opts.Scope)
	}
	return nil
}

func managerInitialSelection(opts manageOptions) (tui.TreeFocus, tui.Scope) {
	initialFocus := tui.FocusTask
	if strings.EqualFold(strings.TrimSpace(opts.Tab), "projects") {
		initialFocus = tui.FocusProject
	}
	initialScope := tui.ScopeAll
	switch strings.ToLower(strings.TrimSpace(opts.Scope)) {
	case "closed":
		initialScope = tui.ScopeClosed
	case "here", "dir":
		initialScope = tui.ScopeHere
	case "active":
		initialScope = tui.ScopeActive
	}
	return initialFocus, initialScope
}
