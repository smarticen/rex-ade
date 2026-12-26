package state

import (
	"sort"
	"strings"
)

// HasMigration reports an in-memory upgrade awaiting a normal writer.
// Snapshot itself is read-only, even on the first run after an upgrade.
func (r *Registry) HasMigration() bool { return r.migrated }

// Before TaskID, the same slug could belong to several projects and tabs.
type legacyTab struct{ root, project, session, window, slug string }

func tabOf(a *Agent) legacyTab {
	return legacyTab{a.Root, a.Project, a.Session, a.Window, a.Task}
}

// Upgrade old records in memory. The result must be identical if multiple
// processes read the file before the first writer persists the upgrade.
func (r *Registry) migrateLegacy() bool {
	changed := r.normalizeInactive()
	var unbound, leads []*Agent
	for _, a := range r.Agents {
		if a.Task != "" && a.TaskID == "" {
			unbound = append(unbound, a)
			if a.Lead {
				leads = append(leads, a)
			}
		}
	}
	if len(unbound) == 0 {
		return changed
	}
	owners := r.legacyOwners(leads)
	fill := map[*Task][]*Agent{}
	linked := map[string]string{}
	for _, a := range unbound {
		t := owners.task(a, r.Agents[a.Parent])
		if t == nil {
			continue
		}
		a.TaskID = t.ID
		linked[a.Block] = t.ID
		if t.Status != TaskStatusActive {
			a.Released = true
		}
		if len(t.Panes) == 0 && a.Parent == "" && a.Assignment == "" {
			fill[t] = append(fill[t], a)
		}
	}
	if len(linked) == 0 {
		return changed
	}
	for t, peers := range fill {
		t.setLegacyPanes(peers)
	}
	r.linkLegacyMessages(linked)
	for i, result := range r.Results {
		if id := linked[result.Block]; id != "" && result.TaskID == "" && matchesResult(r.Agents[result.Block], &result) {
			r.Results[i].TaskID = id
		}
	}
	return true
}

func (r *Registry) linkLegacyMessages(linked map[string]string) {
	// Older senders copied Agent.Task into Message.TaskID when the recipient
	// had no stable ID. Preserve any evidence of a real, even deleted, task.
	known := taskIDs{}
	for _, a := range r.Agents {
		known[a.TaskID] = true
	}
	for _, result := range r.Results {
		known[result.TaskID] = true
	}
	for i := range r.Messages {
		msg := &r.Messages[i]
		id := linked[msg.ToBlock]
		if msg.TaskID == "" {
			if id != "" {
				msg.TaskID = id
			} else if r.Agents[msg.ToBlock] == nil {
				msg.TaskID = linked[msg.FromBlock]
			}
		} else if id != "" && r.Tasks[msg.TaskID] == nil && !known[msg.TaskID] && r.matchesLegacyRoute(*msg) {
			msg.TaskID = id
		}
	}
}

func (r *Registry) matchesLegacyRoute(msg Message) bool {
	to := r.Agents[msg.ToBlock]
	if to == nil || to.Task != msg.TaskID || to.Alias != msg.ToAlias {
		return false
	}
	if msg.FromBlock == "" {
		return msg.FromAlias == "user" && msg.Group == "" && msg.InReplyTo == "" && !msg.ExpectReply
	}
	from := r.Agents[msg.FromBlock]
	return from != nil && from.Alias == msg.FromAlias && from.TaskID == to.TaskID && tabOf(from) == tabOf(to)
}

func (r *Registry) normalizeInactive() bool {
	inactive := taskIDs{}
	for _, t := range r.Tasks {
		if t.Status != "inactive" {
			continue
		}
		t.Status = TaskStatusClosed
		if t.ClosedAt.IsZero() {
			t.ClosedAt = t.UpdatedAt
		}
		inactive[t.ID] = true
	}
	if len(inactive) == 0 {
		return false
	}
	// A legacy slug alone does not prove membership in a reused tab.
	// Unbound agents are resolved separately by pane and tab below.
	for _, a := range r.Agents {
		if inactive[a.TaskID] {
			a.Released = true
		}
	}
	return true
}

type legacyOwners struct {
	byBlock      map[string]*Task
	live, closed map[legacyTab]*Task
}

func (o legacyOwners) recordLead(a *Agent, t *Task) {
	o.byBlock[a.Block] = t
	group := o.live
	if t.Status != TaskStatusActive {
		group = o.closed
	}
	key := tabOf(a)
	if previous, known := group[key]; known && previous != t {
		// Two leads in the same tab and generation are ambiguous. Only
		// explicit pane bindings or a known parent can identify a peer.
		group[key] = nil
	} else {
		group[key] = t
	}
}

func (o legacyOwners) task(a, parent *Agent) *Task {
	if t, known := o.byBlock[a.Block]; known {
		return t
	}
	key := tabOf(a)
	if parent != nil {
		if tabOf(parent) != key {
			return nil
		}
		if t, known := o.byBlock[parent.Block]; known {
			return t
		}
	}
	if t, known := o.closed[key]; a.Released && known {
		return t
	}
	if t, known := o.live[key]; known {
		return t
	}
	return o.closed[key]
}

func (r *Registry) legacyOwners(leads []*Agent) legacyOwners {
	o := legacyOwners{map[string]*Task{}, map[legacyTab]*Task{}, map[legacyTab]*Task{}}
	// An existing pane binding takes precedence over a reused slug or tab.
	empty := map[string]*Task{}
	for _, t := range r.Tasks {
		if len(t.Panes) == 0 {
			empty[t.ID] = t
		}
		for _, p := range t.Panes {
			a := r.Agents[p.BlockID]
			if a == nil {
				continue
			}
			if a.TaskID != "" {
				// A legacy client may have added a teammate after the lead
				// was migrated. Only a matching live lead anchors such a tab.
				if a.TaskID == t.ID && a.Lead && !a.Released && !p.Closed &&
					t.Status == TaskStatusActive && matchesLegacyPane(t, p, a) {
					o.recordLead(a, t)
				}
				continue
			}
			if !matchesLegacyPane(t, p, a) {
				// A reused block must not fall back to a slug match.
				if o.byBlock[p.BlockID] == nil {
					o.byBlock[p.BlockID] = nil
				}
			} else if preferTask(t, o.byBlock[p.BlockID]) {
				o.byBlock[p.BlockID] = t
			}
		}
	}
	if len(leads) == 0 {
		return o
	}
	sort.Slice(leads, func(i, j int) bool {
		a, b := leads[i], leads[j]
		if a.Released != b.Released {
			return !a.Released
		}
		if !a.Updated.Equal(b.Updated) {
			return a.Updated.After(b.Updated)
		}
		return a.Block < b.Block
	})
	// Reserve every original slug before assigning suffixes. A second "api"
	// cannot take "api-2" if a different legacy task already used that name.
	importing := make(map[legacyTab]bool, len(leads))
	for _, a := range leads {
		importing[tabOf(a)] = true
	}
	used := r.reservedIDs(importing)
	reserved := make(taskIDs, len(used)+len(leads))
	for id := range used {
		reserved[id] = true
	}
	for _, a := range r.Agents {
		reserved[a.TaskKey()] = true
	}
	for _, a := range leads {
		t := o.byBlock[a.Block]
		if existing := empty[a.Task]; t == nil && existing != nil && matchesLegacyTab(existing, a) && (existing.Status == TaskStatusActive) == !a.Released {
			t = existing
			delete(empty, a.Task)
		}
		if t == nil {
			id := a.Task
			if used[id] {
				id = reserved.next(id)
			}
			used[id], reserved[id] = true, true
			t = legacyTask(id, a)
			r.Tasks[id] = t
		}
		o.recordLead(a, t)
	}
	return o
}

func matchesLegacyTab(t *Task, a *Agent) bool {
	return a.Root == t.Root && a.Session == t.SessionID && a.Window == t.WindowID &&
		(t.Project == "" || a.Project == "" || t.Project == a.Project)
}

func matchesLegacyPane(t *Task, p TaskPane, a *Agent) bool {
	return matchesLegacyTab(t, a) && (a.Task == "" || a.Task == t.ID || a.Task == t.Name) &&
		p.BlockID == a.Block && (p.Alias == "" || strings.EqualFold(p.Alias, a.Alias)) &&
		(p.PaneToken == "" || p.PaneToken == a.PaneToken)
}

func matchesResult(a, result *Agent) bool {
	return a != nil && tabOf(a) == tabOf(result) &&
		(result.Alias == "" || strings.EqualFold(result.Alias, a.Alias)) &&
		(result.PaneToken == "" || result.PaneToken == a.PaneToken)
}

func (t *Task) setLegacyPanes(peers []*Agent) {
	sort.Slice(peers, func(i, j int) bool {
		a, b := peers[i], peers[j]
		if a.Lead != b.Lead {
			return a.Lead
		}
		if !a.Updated.Equal(b.Updated) {
			return a.Updated.Before(b.Updated)
		}
		return a.Block < b.Block
	})
	for _, peer := range peers {
		dir := peer.WorkDir
		if dir == "" {
			dir = t.WorkDir
		}
		t.Panes = append(t.Panes, TaskPane{
			Order: len(t.Panes), Alias: peer.Alias, Member: strings.TrimPrefix(peer.Alias, "@"), Lead: peer.Lead,
			Harness: peer.Harness, Model: peer.Model, Reasoning: peer.Reasoning, Permission: peer.Permission, ReviewOnly: peer.ReviewOnly,
			Lifecycle: peer.Lifecycle, Repo: peer.Repo, WorkDir: dir, BlockID: peer.Block, PaneToken: peer.PaneToken,
			AgentSessionID: peer.AgentSessionID, StartedAt: peer.Updated, Closed: t.Status == TaskStatusActive && peer.Released,
		})
	}
}

func legacyTask(id string, a *Agent) *Task {
	t := &Task{
		ID: id, Name: a.Task, Project: a.Project, Root: a.Root, WorkDir: a.WorkDir, SessionID: a.Session, WindowID: a.Window,
		Manual: a.Manual, Status: TaskStatusActive, CreatedAt: a.Updated, UpdatedAt: a.Updated,
		Layout: TaskLayout{ShowBoard: a.BoardBlock != "", BoardBlock: a.BoardBlock, BoardRatio: a.BoardRatio, LeadWorkerRatio: 0.65},
	}
	if t.WorkDir == "" {
		t.WorkDir = t.Root
	}
	if a.Released {
		t.Status = TaskStatusClosed
		t.ClosedAt = a.Updated
	}
	return t
}
