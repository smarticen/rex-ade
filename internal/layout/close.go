package layout

import (
	"fmt"
	"strings"
	"time"

	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
)

// CloseTask is intentionally more restrictive than closing a tab in Rex.
// A tab the user supplied, an unrelated split, or a pending delivery belongs
// to the user. Even a matching title cannot authorize closing those panes.
func (s *Scheduler) CloseTask(query string) error {
	unlock, err := state.LockOperation(s.Paths.StateDir, "layout")
	if err != nil {
		return err
	}
	defer unlock()
	snapshot, err := state.Snapshot(s.Paths.StateDir)
	if err != nil {
		return err
	}
	t, err := snapshot.FindTask(query)
	if err != nil {
		return err
	}
	if t.Manual {
		return fmt.Errorf("close manually created tabs in Rex")
	}
	if t.Status != state.TaskStatusActive || t.SessionID == "" || t.WindowID == "" {
		return fmt.Errorf("task %q is not active", t.DisplayName())
	}

	// Hold the writer lock for the final guard and close only. A concurrent
	// send must either be seen here or find a released pane afterwards.
	reg, err := state.Open(s.Paths.StateDir)
	if err != nil {
		return err
	}
	defer reg.Close()
	task := reg.Tasks[t.ID]
	if !task.SameLayout(t) || task.Manual {
		return fmt.Errorf("task %s changed while closing", t.ID)
	}
	blocks, err := s.Client.ListBlocks(t.SessionID, t.WindowID)
	if err != nil {
		return err
	}
	if err := verifyClose(reg, task, blocks); err != nil {
		return err
	}
	if err := s.Client.CloseWindow(task.WindowID); err != nil {
		return err
	}
	now := time.Now().UTC()
	// The user may have closed a worker since the last manager refresh.
	reg.ObserveTab(t, blockIDs(blocks), now)
	reg.ReleaseTask(task)
	task.Status = state.TaskStatusClosed
	task.ClosedAt, task.UpdatedAt = now, now
	return reg.Save()
}

func verifyClose(reg *state.Registry, t *state.Task, blocks []rex.Block) error {
	if len(blockIDs(blocks)) != len(blocks) {
		return fmt.Errorf("duplicate pane in tab %s", t.WindowID)
	}
	foundLead := false
	for _, b := range blocks {
		if b.SessionID != t.SessionID || b.WindowID != t.WindowID || b.ID == "" {
			return fmt.Errorf("unexpected pane in tab %s", t.WindowID)
		}
		if t.Layout.ShowBoard && b.ID == t.Layout.BoardBlock && (b.Label == "workflow" || strings.HasPrefix(b.Label, "workflow-")) {
			continue
		}
		a := reg.Agents[b.ID]
		if !t.Owns(a) || !a.Matches(b) || a.Manual || reg.Pending(b.ID) != nil || a.Awaiting {
			return fmt.Errorf("unmanaged pane or pending message in %s", b.ID)
		}
		foundLead = foundLead || a.Lead
	}
	if !foundLead {
		return fmt.Errorf("no managed lead in %s", t.WindowID)
	}
	return nil
}
