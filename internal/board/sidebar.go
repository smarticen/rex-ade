package board

import (
	"context"
	"math"
	"time"

	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
)

// The original shell can stop as it closes its own pane. Wait for its
// layout operation and for the client's asynchronous split balancing. Never
// resize from the regular refresh loop or when only a snapshot was requested.
func settleSidebar(parent context.Context, opts CollectOptions) {
	if opts.BlockID == "" || opts.TaskSlug == "" || opts.SessionID == "" || opts.WindowID == "" || opts.Paths.StateDir == "" {
		return
	}
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	if cli, ok := opts.Client.(*rex.CLIClient); ok {
		opts.Client = cli.WithContext(ctx)
	}
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			unlock, acquired, err := state.TryLockOperation(opts.Paths.StateDir, "layout")
			if err != nil {
				return
			}
			if acquired {
				unlock()
				select {
				case <-ctx.Done():
				case <-time.After(250 * time.Millisecond):
					checkSidebar(ctx, opts)
				}
				return
			}
		}
	}
}

func checkSidebar(ctx context.Context, opts CollectOptions) {
	view, ok := opts.Client.(interface {
		PaneRatio(session, window, left, right string) (float64, error)
	})
	if !ok || ctx.Err() != nil {
		return
	}
	reg, err := state.Snapshot(opts.Paths.StateDir)
	if err != nil {
		return
	}
	task := reg.Tasks[opts.TaskSlug]
	if task == nil || task.Status != state.TaskStatusActive || task.SessionID != opts.SessionID || task.WindowID != opts.WindowID ||
		!task.Layout.ShowBoard || task.Layout.BoardBlock != opts.BlockID || task.Layout.KeepShell {
		return
	}
	pct := task.Layout.BoardRatio
	if pct < 10 || pct > 45 {
		return
	}
	for _, p := range task.Panes {
		if !p.Lead || p.Closed || p.BlockID == "" {
			continue
		}
		lead := reg.Agents[p.BlockID]
		if lead == nil || !lead.Lead || lead.Released || lead.PaneToken != p.PaneToken || !task.Owns(lead) {
			return
		}
		current, err := view.PaneRatio(opts.SessionID, opts.WindowID, opts.BlockID, p.BlockID)
		target := float64(pct) / 100
		if err != nil || math.Abs(current-target) < 0.001 || ctx.Err() != nil {
			return
		}
		// Leave any other divider position, including a manual drag, alone.
		if math.Abs(current-.5) < 0.001 || len(task.Panes) > 1 && math.Abs(current-1.0/3) < 0.001 {
			_ = opts.Client.ResizePane(opts.SessionID, "horizontal", opts.BlockID, p.BlockID, target)
		}
		return
	}
}
