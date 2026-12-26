package state

import (
	"strings"
	"time"
)

// Owns never falls back to a reused window when a stable task ID is available.
func (t *Task) Owns(a *Agent) bool {
	if t == nil || a == nil {
		return false
	}
	if a.TaskID != "" {
		return a.TaskID == t.ID
	}
	if !matchesLegacyTab(t, a) {
		return false
	}
	for _, p := range t.Panes {
		if p.BlockID == a.Block {
			return matchesLegacyPane(t, p, a)
		}
	}
	return a.Task != "" && a.Task == t.ID && len(t.Panes) == 0
}

// SameLayout rejects late observations from a previous restore, or from a
// snapshot taken before another process added a teammate to this tab.
func (t *Task) SameLayout(before *Task) bool {
	if t == nil || before == nil || t.ID != before.ID || t.Status != before.Status ||
		t.SessionID != before.SessionID || t.WindowID != before.WindowID ||
		t.ResumeCount != before.ResumeCount || t.Layout.BoardBlock != before.Layout.BoardBlock ||
		len(t.Panes) != len(before.Panes) {
		return false
	}
	for i, p := range t.Panes {
		old := before.Panes[i]
		if p.BlockID != old.BlockID || p.PaneToken != old.PaneToken || p.Closed != old.Closed {
			return false
		}
	}
	return true
}

func (r *Registry) ReleaseTask(t *Task) {
	for _, a := range r.Agents {
		if t.Owns(a) {
			if a.TaskID == "" {
				a.TaskID = t.ID
			}
			a.Released = true
		}
	}
}

// NeedsObservation avoids opening a writer on every unchanged screen refresh.
func (t *Task) NeedsObservation(live map[string]bool) bool {
	if t == nil || t.Status != TaskStatusActive {
		return false
	}
	if t.Layout.ShowBoard && t.Layout.BoardBlock != "" && !live[t.Layout.BoardBlock] {
		return true
	}
	found := false
	for _, p := range t.Panes {
		if p.Closed || p.BlockID == "" {
			continue
		}
		if !live[p.BlockID] {
			return true
		}
		found = true
	}
	return !found
}

// ObserveTab reconciles one successful Rex snapshot. Callers must skip failed
// probes. If the whole tab disappears, preserve the set that was alive just
// before close. Only individually missing panes get marked Closed.
func (r *Registry) ObserveTab(before *Task, live map[string]bool, now time.Time) bool {
	if before == nil || before.Status != TaskStatusActive {
		return false
	}
	t := r.Tasks[before.ID]
	if !t.SameLayout(before) {
		return false
	}
	alive := false
	for _, p := range t.Panes {
		if !p.Closed && p.BlockID != "" && live[p.BlockID] {
			alive = true
			break
		}
	}
	if !alive {
		t.Status = TaskStatusClosed
		t.ClosedAt, t.UpdatedAt = now, now
		r.ReleaseTask(t)
		return true
	}
	changed := false
	for i, p := range t.Panes {
		if p.Closed || p.BlockID == "" || live[p.BlockID] {
			continue
		}
		t.Panes[i].Closed = true
		if a := r.Agents[p.BlockID]; t.Owns(a) {
			a.Released = true
		}
		changed = true
	}
	if t.Layout.ShowBoard && t.Layout.BoardBlock != "" && !live[t.Layout.BoardBlock] {
		t.Layout.ShowBoard = false
		t.Layout.BoardBlock = ""
		for _, p := range t.Panes {
			if a := r.Agents[p.BlockID]; p.Lead && t.Owns(a) {
				a.BoardBlock = ""
			}
		}
		changed = true
	}
	if changed {
		t.UpdatedAt = now
	}
	return changed
}

// BindDiscovered links a conversation only to the exact pane that was probed.
// A numeric slice index is not an identity across concurrent restores.
func (r *Registry) BindDiscovered(taskID string, old TaskPane, sid string) bool {
	t := r.Tasks[taskID]
	if t == nil || sid == "" || old.BlockID == "" {
		return false
	}
	for _, other := range r.Tasks {
		for _, p := range other.Panes {
			if p.AgentSessionID == sid {
				return false
			}
		}
	}
	for i, p := range t.Panes {
		if p.BlockID != old.BlockID || p.PaneToken != old.PaneToken || p.AgentSessionID != "" {
			continue
		}
		t.Panes[i].AgentSessionID = sid
		if a := r.Agents[p.BlockID]; t.Owns(a) && a.AgentSessionID == "" {
			a.AgentSessionID = sid
		}
		return true
	}
	return false
}

// UpsertPane keeps a single resumable slot for each alias. A replacement
// inherits the order of a previously closed slot, never its conversation ID.
func (t *Task) UpsertPane(p TaskPane) {
	slots := t.Panes[:0]
	replaced := false
	for _, old := range t.Panes {
		if !strings.EqualFold(old.Alias, p.Alias) {
			slots = append(slots, old)
		} else if !replaced {
			p.Order = old.Order
			slots = append(slots, p)
			replaced = true
		}
	}
	if !replaced {
		slots = append(slots, p)
	}
	t.Panes = slots
}
