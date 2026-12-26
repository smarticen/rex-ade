package main

import (
	"fmt"
	"os"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
)

// origin identifies the tab in which an action was invoked. A new editor,
// dashboard or floating terminal has its own REX_BLOCK and working directory.
type origin struct {
	SessionID, WindowID, Root string
	Task                      *state.Task
}

func resolveOrigin(client rex.Client, paths config.Paths, blockID, sessionID, windowID, root string) (origin, error) {
	o := origin{SessionID: sessionID, WindowID: windowID, Root: root}
	if blockID != "" {
		pane, err := rex.Inspect(client, blockID)
		if err != nil {
			return origin{}, err
		}
		if pane.ID != blockID || pane.WindowID == "" || pane.SessionID == "" ||
			(sessionID != "" && sessionID != pane.SessionID) || (windowID != "" && windowID != pane.WindowID) {
			return origin{}, fmt.Errorf("source pane does not belong to the requested tab")
		}
		o.SessionID, o.WindowID = pane.SessionID, pane.WindowID
	}
	if o.SessionID != "" && o.WindowID != "" && paths.StateDir != "" {
		reg, err := state.Snapshot(paths.StateDir)
		if err != nil {
			return origin{}, err
		}
		if task := reg.FindTaskByWindow(o.SessionID, o.WindowID); task != nil && task.Status == state.TaskStatusActive {
			o.Task = task
			if o.Root == "" {
				o.Root = task.Root
			}
		}
	}
	localSource := blockID != "" && blockID == os.Getenv("REX_BLOCK")
	if o.Root == "" && (localSource || blockID == "" && sessionID == "" && windowID == "") {
		o.Root = os.Getenv("REX_ADE_ROOT")
	}
	if o.Root == "" && blockID != "" {
		cwd, err := client.BlockCwd(blockID)
		if err != nil {
			return origin{}, err
		}
		if cwd == "" && blockID != os.Getenv("REX_BLOCK") {
			return origin{}, fmt.Errorf("source pane has no working directory")
		}
		o.Root = cwd
	}
	var err error
	o.Root, err = config.ResolveProjectRoot(o.Root)
	return o, err
}
