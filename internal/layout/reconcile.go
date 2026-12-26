package layout

import (
	"cmp"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/smarticen/rex-ade/internal/session"
	"github.com/smarticen/rex-ade/internal/state"
)

type paneLink struct {
	task string
	pane state.TaskPane
	id   string
}

// ReconcileTasks probes Rex and native sessions without a registry lock. One
// list per active session covers all its tabs. Missing and failed probes are
// distinct: a failed list must not turn cached tasks into closed tasks.
func (s *Scheduler) ReconcileTasks(opts session.DiscoverOptions) ([]*state.Task, bool, error) {
	return s.reconcile(&opts, "")
}

// InspectTask probes only the selected tab and provider indexes it needs.
// Reserve linked conversations from all other tasks before probing.
func (s *Scheduler) InspectTask(query string, opts session.DiscoverOptions) (*state.Task, bool, error) {
	if strings.TrimSpace(query) == "" {
		return nil, false, fmt.Errorf("task identifier required")
	}
	tasks, online, err := s.reconcile(&opts, query)
	if err != nil {
		return nil, online, err
	}
	return tasks[0], online, nil
}

// RefreshTasks is the cheap path for live views. Linking native conversations
// is reserved for explicit inspection and resume.
func (s *Scheduler) RefreshTasks() ([]*state.Task, bool, error) {
	return s.reconcile(nil, "")
}

func (s *Scheduler) reconcile(opts *session.DiscoverOptions, query string) ([]*state.Task, bool, error) {
	snap, err := state.Snapshot(s.Paths.StateDir)
	if err != nil {
		return nil, false, err
	}
	legacy := snap.HasMigration()
	var tasks []*state.Task
	if query != "" {
		selected, err := snap.FindTask(query)
		if err != nil {
			return nil, false, err
		}
		tasks = []*state.Task{selected}
	} else {
		tasks = sortedTasks(snap)
	}
	live, online := s.liveTabs(tasks)
	for _, t := range tasks {
		if panes, ok := live[t.ID]; ok && !t.NeedsObservation(panes) {
			delete(live, t.ID)
		}
	}
	var links []paneLink
	if opts != nil {
		links = s.discoverPanes(tasks, snap.Tasks, *opts)
	}
	if !legacy && len(live) == 0 && len(links) == 0 {
		return tasks, online, nil
	}
	reg, err := state.Open(s.Paths.StateDir)
	if err != nil {
		return nil, online, err
	}
	defer reg.Close()
	dirty := reg.HasMigration()
	now := time.Now().UTC()
	for _, l := range links {
		if reg.BindDiscovered(l.task, l.pane, l.id) {
			dirty = true
		}
	}
	for _, t := range tasks {
		if blocks, ok := live[t.ID]; ok && reg.ObserveTab(t, blocks, now) {
			dirty = true
		}
	}
	if dirty {
		if err := reg.Save(); err != nil {
			return nil, online, err
		}
	}
	if query != "" {
		selected := reg.Tasks[tasks[0].ID]
		if selected == nil {
			return nil, online, fmt.Errorf("task %q no longer exists", query)
		}
		return []*state.Task{selected}, online, nil
	}
	return sortedTasks(reg), online, nil
}

// refreshSelection limits an action to the session the user selected, even
// if another session is offline. Keep the exact ID across both reads.
func (s *Scheduler) refreshSelection(query string) (*state.Task, error) {
	if strings.TrimSpace(query) == "" {
		return nil, fmt.Errorf("task identifier required")
	}
	tasks, online, err := s.reconcile(nil, query)
	if err != nil {
		return nil, err
	}
	t := tasks[0]
	if t.Status == state.TaskStatusActive && (!online || t.SessionID == "" || t.WindowID == "") {
		return nil, fmt.Errorf("cannot verify active task %s in Rex", t.ID)
	}
	return t, nil
}

func sortedTasks(reg *state.Registry) []*state.Task {
	tasks := make([]*state.Task, 0, len(reg.Tasks))
	for _, t := range reg.Tasks {
		if t != nil {
			tasks = append(tasks, t)
		}
	}
	sort.Slice(tasks, func(i, j int) bool {
		if !tasks[i].UpdatedAt.Equal(tasks[j].UpdatedAt) {
			return tasks[i].UpdatedAt.After(tasks[j].UpdatedAt)
		}
		return tasks[i].ID < tasks[j].ID
	})
	return tasks
}

func (s *Scheduler) liveTabs(tasks []*state.Task) (map[string]map[string]bool, bool) {
	if s.Client == nil {
		return nil, false
	}
	sessions, err := s.Client.ListSessions()
	if err != nil {
		return nil, false
	}
	available := map[string]bool{}
	for _, ses := range sessions {
		if ses.ID == "" || available[ses.ID] {
			return nil, false
		}
		available[ses.ID] = true
	}
	bySession := map[string][]*state.Task{}
	for _, t := range tasks {
		if t.Status == state.TaskStatusActive && t.SessionID != "" && t.WindowID != "" {
			bySession[t.SessionID] = append(bySession[t.SessionID], t)
		}
	}
	result := map[string]map[string]bool{}
	complete := true
	for sid, group := range bySession {
		if !available[sid] {
			for _, t := range group {
				result[t.ID] = nil
			}
			continue
		}
		blocks, err := s.Client.ListBlocks(sid, "")
		if err != nil {
			complete = false
			continue
		}
		windows := map[string]map[string]bool{}
		seen := map[string]bool{}
		valid := true
		for _, block := range blocks {
			if block.SessionID != sid || block.WindowID == "" || block.ID == "" || seen[block.ID] {
				valid = false
				break
			}
			seen[block.ID] = true
			if windows[block.WindowID] == nil {
				windows[block.WindowID] = map[string]bool{}
			}
			windows[block.WindowID][block.ID] = true
		}
		if !valid {
			complete = false
			continue
		}
		for _, t := range group {
			result[t.ID] = windows[t.WindowID]
		}
	}
	return result, complete
}

func (s *Scheduler) conversationScan(all map[string]*state.Task, opts session.DiscoverOptions) *session.Scan {
	if s.Registry != nil && opts.OpenCodeBin == "" {
		if h, ok := s.Registry.Resolve("opencode"); ok {
			opts.OpenCodeBin = h.Bin
		}
	}
	for _, t := range all {
		for _, p := range t.Panes {
			if p.AgentSessionID == "" && strings.EqualFold(p.Harness, "opencode") {
				opts.OpenCodePanes = append(opts.OpenCodePanes, session.PaneLifetime{
					Dir: cmp.Or(p.WorkDir, t.WorkDir, t.Root), Started: p.StartedAt, Closed: t.ClosedAt,
				})
			}
		}
	}
	return session.NewScan(opts)
}

func (s *Scheduler) discoverPanes(tasks []*state.Task, all map[string]*state.Task, opts session.DiscoverOptions) []paneLink {
	used := map[string]bool{}
	for _, t := range all {
		for _, p := range t.Panes {
			if p.AgentSessionID != "" {
				used[p.AgentSessionID] = true
			}
		}
	}
	scan := s.conversationScan(all, opts)
	var links []paneLink
	for _, t := range tasks {
		for _, p := range t.Panes {
			if p.AgentSessionID != "" || (p.PaneToken == "" && !strings.EqualFold(p.Harness, "opencode")) {
				continue
			}
			workdir := cmp.Or(p.WorkDir, t.WorkDir, t.Root)
			if id, ok := scan.Discover(p.Harness, p.PaneToken, workdir, p.StartedAt, used); ok && id != "" {
				used[id] = true
				links = append(links, paneLink{t.ID, p, id})
			}
		}
	}
	return links
}
