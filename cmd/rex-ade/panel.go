package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/layout"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/session"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/tui"
)

const (
	managerPaneLabel = "ade-manager"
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
}

func cmdManage(client rex.Client, sched *layout.Scheduler, paths config.Paths, args []string) {
	fs := flag.NewFlagSet("manage", flag.ExitOnError)
	sessionFlag := fs.String("session", "", "Rex session ID")
	windowFlag := fs.String("window", "", "Rex window/tab ID")
	blockFlag := fs.String("block", "", "Rex block ID that triggered the manager")
	inside := fs.Bool("inside", false, "run the manager TUI in this terminal")
	tabFlag := fs.String("tab", "tasks", "initial tab: tasks|projects")
	scopeFlag := fs.String("scope", "", "initial task scope: all|active|closed|here")
	rootFlag := fs.String("root", "", "project root used for the This Dir scope")
	parseFlags(fs, args)

	opts := manageOptions{
		SessionID: *sessionFlag,
		WindowID:  *windowFlag,
		BlockID:   *blockFlag,
		Root:      *rootFlag,
		Tab:       *tabFlag,
		Scope:     *scopeFlag,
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
	if opts.BlockID != "" {
		if block, err := client.GetBlock(opts.BlockID); err == nil {
			if opts.SessionID == "" {
				opts.SessionID = block.SessionID
			}
			if opts.WindowID == "" {
				opts.WindowID = block.WindowID
			}
			if opts.Root == "" {
				if cwd, cwdErr := client.BlockCwd(opts.BlockID); cwdErr == nil && cwd != "" {
					opts.Root = cwd
				}
			}
		}
	}
	if opts.SessionID == "" {
		if err := runManagerTUI(sched, paths, opts); err != nil {
			fatal(err)
		}
		return
	}
	if err := openManagerLayer(client, opts); err != nil {
		fatal(err)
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
	if layers, err := client.ListFloatingLayers(opts.SessionID, opts.WindowID); err == nil {
		for _, layer := range layers {
			for _, block := range layer.Blocks {
				if block.Label != managerPaneLabel {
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
				fmt.Printf("Focused manager pane %s\n", block.ID)
				return nil
			}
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
	env := map[string]string{}
	for _, key := range []string{"REX_ADE_STATE_DIR", "REX_ADE_CONFIG_DIR"} {
		if value := os.Getenv(key); value != "" {
			env[key] = value
		}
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
	fmt.Printf("Opened manager pane %s (%s)\n", blockID, layer.ID)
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
	block, err := sched.Client.GetBlock(opts.BlockID)
	if err != nil || block.SessionID == "" {
		return false
	}
	opts.SessionID = block.SessionID
	opts.WindowID = block.WindowID
	if opts.Root == "" {
		if cwd, cwdErr := sched.Client.BlockCwd(opts.BlockID); cwdErr == nil && cwd != "" {
			opts.Root = cwd
		}
	}
	if err := openManagerLayer(sched.Client, opts); err != nil {
		fmt.Fprintf(os.Stderr, "rex-ade: floating manager unavailable: %v\n", err)
		return false
	}
	return true
}

func runManagerTUI(sched *layout.Scheduler, paths config.Paths, opts manageOptions) error {
	resolveManagerRoot(&opts)
	initialTab, initialScope := managerInitialSelection(opts)
	status := ""
	for {
		tasks, _, err := sched.ReconcileTasks(session.DiscoverOptions{})
		if err != nil {
			return err
		}
		projects, err := paths.ListProjects()
		if err != nil {
			return err
		}
		result, err := tui.RunManager(tui.ManagerOptions{
			Tasks:         tasks,
			Projects:      projects,
			Paths:         paths,
			ProjectRoot:   opts.Root,
			InitialTab:    initialTab,
			InitialScope:  initialScope,
			InitialStatus: status,
			OnRename: func(taskID, newName string) (*state.Task, error) {
				return sched.RenameTask(taskID, newName)
			},
			OnArchive: func(taskID string) (*state.Task, error) {
				return sched.ArchiveTask(taskID)
			},
			OnDelete: func(taskID string) error {
				_, err := sched.DeleteTask(taskID, false)
				return err
			},
			OnForget: func(projectKey string) error {
				return paths.RemoveProject(projectKey)
			},
		})
		if err != nil {
			return err
		}
		status = ""

		switch result.Action {
		case tui.ManagerResume, tui.ManagerResumeFresh:
			if err := ensureRuntimeAssets(paths); err != nil {
				status = "Resume failed: " + err.Error()
				continue
			}
			res, err := sched.ResumeTask(layout.ResumeOptions{
				TaskQuery:    result.TaskID,
				CurrentBlock: os.Getenv("REX_BLOCK"),
				NewTab:       true,
				Fresh:        result.Action == tui.ManagerResumeFresh,
			})
			if err != nil {
				status = "Resume failed: " + err.Error()
				continue
			}
			if res.AlreadyActive {
				fmt.Printf("Focused active task %s (%s)\n", res.Task.DisplayName(), res.Task.ID)
			} else {
				fmt.Printf("Resumed task %s (%s) window=%s\n", res.Task.DisplayName(), res.Task.ID, res.WindowID)
			}
			return nil
		case tui.ManagerOpenProject:
			root := result.ProjectRoot
			if root == "" {
				for _, rec := range projects {
					if rec.Key == result.ProjectKey {
						root = rec.Root
						break
					}
				}
			}
			if root == "" {
				status = fmt.Sprintf("Open failed: project %q not found", result.ProjectKey)
				continue
			}
			opened, err := sched.OpenProject(root)
			if err != nil {
				status = "Open failed: " + err.Error()
				continue
			}
			action := "Focused"
			if opened.Created {
				action = "Created"
			}
			fmt.Printf("%s project session %s (%s)\n", action, opened.Session.Label, opened.Session.ID)
			return nil
		default:
			return nil
		}
	}
}
func managerInitialSelection(opts manageOptions) (tui.ManagerTab, tui.Scope) {
	initialTab := tui.TabTasks
	if strings.EqualFold(strings.TrimSpace(opts.Tab), "projects") {
		initialTab = tui.TabProjects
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
	return initialTab, initialScope
}
