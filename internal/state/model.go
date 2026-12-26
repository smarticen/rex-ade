package state

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/smarticen/rex-ade/internal/rex"
)

const (
	TaskStatusActive   = "active"
	TaskStatusClosed   = "closed"
	TaskStatusArchived = "archived"
)

type Agent struct {
	Block, Session, Window    string
	Project, Root, Task       string
	TaskID                    string `json:"TaskID,omitempty"`
	Alias, Lifecycle, Harness string
	PaneToken                 string `json:"PaneToken,omitempty"`
	AgentSessionID            string `json:"AgentSessionID,omitempty"`
	Model                     string `json:"Model,omitempty"`
	Reasoning                 string `json:"Reasoning,omitempty"`
	Permission                string `json:"Permission,omitempty"`
	WorkDir                   string `json:"WorkDir,omitempty"`
	Repo                      string `json:"Repo,omitempty"`
	BoardBlock                string `json:"BoardBlock,omitempty"`
	BoardRatio                int    `json:"BoardRatio,omitempty"`
	ReviewOnly                bool   `json:"ReviewOnly,omitempty"`
	Lead, Manual, Released    bool

	Parent, Assignment string
	Phase, Result      string
	Updated            time.Time

	Awaiting    bool
	SubmittedAt time.Time
}

func (agent *Agent) Matches(block rex.Block) bool {
	return agent != nil && !agent.Released && agent.Block != "" && agent.Block == block.ID && agent.Window == block.WindowID && agent.Session == block.SessionID && agent.Alias == block.Label
}
func (agent *Agent) Transition(phase, result string) error {
	if agent.Released || agent.Phase == "completed" || agent.Phase == "failed" {
		return fmt.Errorf("assignment already closed")
	}
	switch phase {
	case "accepted":
		if agent.Phase != "ready" {
			return fmt.Errorf("assignment already accepted")
		}
	case "working":
	case "blocked", "completed", "failed":
		if result == "" {
			return fmt.Errorf("reason or result required")
		}
	default:
		return fmt.Errorf("invalid phase %q", phase)
	}
	agent.Phase, agent.Result, agent.Updated = phase, result, time.Now().UTC()
	return nil
}

type Message struct {
	ID, Group               string
	TaskID                  string `json:"TaskID,omitempty"`
	Mode                    string `json:"Mode,omitempty"`
	FromBlock, FromAlias    string
	ToBlock, ToAlias        string
	Body, InReplyTo, Status string
	ExpectReply             bool
	CreatedAt               time.Time
}

// TaskLayout captures the layout geometry of a task tab so it can be restored accurately.
type TaskLayout struct {
	ShowBoard       bool    `json:"show_board"`
	BoardBlock      string  `json:"board_block,omitempty"`
	BoardRatio      int     `json:"board_ratio,omitempty"`
	KeepShell       bool    `json:"keep_shell,omitempty"`
	LeadWorkerRatio float64 `json:"lead_worker_ratio,omitempty"`
}

// Restored resolves old or missing split settings once for both preview
// and launch. Showing a board still requires a board in the saved layout.
func (l TaskLayout) Restored(noBoard, keepShell bool) TaskLayout {
	l.ShowBoard = l.ShowBoard && !noBoard
	l.KeepShell = keepShell
	if l.BoardRatio < 10 || l.BoardRatio > 45 {
		l.BoardRatio = 16
	}
	if !(l.LeadWorkerRatio > 0 && l.LeadWorkerRatio < 1) {
		l.LeadWorkerRatio = 0.65
	}
	return l
}

// TaskPane snapshots one managed agent pane belonging to a task tab.
type TaskPane struct {
	Order          int       `json:"order"`
	Alias          string    `json:"alias"`
	Member         string    `json:"member"`
	Lead           bool      `json:"lead,omitempty"`
	Harness        string    `json:"harness"`
	Model          string    `json:"model,omitempty"`
	Reasoning      string    `json:"reasoning,omitempty"`
	Permission     string    `json:"permission,omitempty"`
	ReviewOnly     bool      `json:"review_only,omitempty"`
	Lifecycle      string    `json:"lifecycle,omitempty"`
	Repo           string    `json:"repo,omitempty"`
	WorkDir        string    `json:"work_dir,omitempty"`
	ContextFile    string    `json:"context_file,omitempty"`
	BlockID        string    `json:"block_id,omitempty"`
	PaneToken      string    `json:"pane_token,omitempty"`
	AgentSessionID string    `json:"agent_session_id,omitempty"`
	StartedAt      time.Time `json:"started_at,omitempty"`
	Closed         bool      `json:"closed,omitempty"`
}

// Task is a first-class resumable task bound to a Rex tab and its agent panes.
type Task struct {
	ID          string     `json:"id"`
	Name        string     `json:"name,omitempty"`
	Project     string     `json:"project"`
	Root        string     `json:"root"`
	WorkDir     string     `json:"work_dir,omitempty"`
	TeamFile    string     `json:"team_file,omitempty"`
	SessionID   string     `json:"session_id,omitempty"`
	WindowID    string     `json:"window_id,omitempty"`
	Manual      bool       `json:"manual,omitempty"`
	Status      string     `json:"status"`
	Layout      TaskLayout `json:"layout"`
	Panes       []TaskPane `json:"panes,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	ClosedAt    time.Time  `json:"closed_at,omitempty"`
	ResumedAt   time.Time  `json:"resumed_at,omitempty"`
	ResumeCount int        `json:"resume_count,omitempty"`
}

// DisplayName returns the human-friendly label for a task.
func (t *Task) DisplayName() string {
	if t == nil {
		return ""
	}
	if t.Name != "" {
		return t.Name
	}
	return t.ID
}

// HasLead is independent of --all-panes. Restores always include the lead,
// even if it was closed individually before the last worker exited.
func (t *Task) HasLead() bool {
	if t != nil {
		for _, p := range t.Panes {
			if p.Lead {
				return true
			}
		}
	}
	return false
}

// ResumablePanes keeps the lead required for a functioning task. Individually
// closed workers are opt-in. Older snapshots could contain successive blocks
// for one alias. Favor the live slot, then its latest replacement.
func (t *Task) ResumablePanes(includeClosed bool) []TaskPane {
	if t == nil || len(t.Panes) == 0 {
		return nil
	}
	var out []TaskPane
	for _, p := range t.Panes {
		if !includeClosed && p.Closed && !p.Lead {
			continue
		}
		// Use the same Unicode case folding as UpsertPane. A stale worker
		// record with the same label must never displace the required lead.
		index := -1
		for i, existing := range out {
			if p.Alias != "" && strings.EqualFold(p.Alias, existing.Alias) {
				index = i
				break
			}
		}
		if index < 0 {
			out = append(out, p)
		} else if old := out[index]; p.Lead && !old.Lead || p.Lead == old.Lead && (!p.Closed || old.Closed) {
			out[index] = p
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Lead != out[j].Lead {
			return out[i].Lead
		}
		return out[i].Order < out[j].Order
	})
	return out
}

// ActivePaneCount counts live panes or the default restore set for a closed task.
func (t *Task) ActivePaneCount() int {
	_, n := t.LinkedSessionCount()
	return n
}

// LinkedSessionCount reports native links over the same set shown in the UI.
func (t *Task) LinkedSessionCount() (int, int) {
	if t == nil {
		return 0, 0
	}
	linked, total := 0, 0
	panes := t.Panes
	restore := t.Status == TaskStatusClosed || t.Status == TaskStatusArchived
	if restore {
		panes = t.ResumablePanes(false)
	}
	for _, p := range panes {
		if !restore && p.Closed {
			continue
		}
		total++
		if p.AgentSessionID != "" {
			linked++
		}
	}
	return linked, total
}

type taskIDs map[string]bool

// Historical records can outlive a deleted task and its agent bindings.
// Only the legacy tabs currently being imported may claim their own slug.
func (registry *Registry) reservedIDs(importing map[legacyTab]bool) taskIDs {
	taken := make(taskIDs, len(registry.Tasks))
	for id := range registry.Tasks {
		taken[id] = true
	}
	for _, a := range registry.Agents {
		if a != nil && (a.TaskID != "" || !importing[tabOf(a)]) {
			taken[a.TaskKey()] = true
		}
	}
	for _, msg := range registry.Messages {
		taken[msg.TaskID] = true
	}
	for _, result := range registry.Results {
		if result.TaskID != "" || !importing[tabOf(&result)] || !matchesResult(registry.Agents[result.Block], &result) {
			taken[result.TaskKey()] = true
		}
	}
	return taken
}

// NextTaskID returns base if unused, otherwise base-2, base-3, ...
func (registry *Registry) NextTaskID(base string) string {
	return registry.reservedIDs(nil).next(base)
}

func (taken taskIDs) next(base string) string {
	base = strings.TrimSpace(base)
	if base == "" {
		base = "task"
	}
	if !taken[base] {
		return base
	}
	for i := 2; ; i++ {
		id := fmt.Sprintf("%s-%d", base, i)
		if !taken[id] {
			return id
		}
	}
}

// ExactTask identifies a specific task selected from a snapshot. A selection
// must never fall through to another task with a similar name after deletion.
func ExactTask(id string) string { return "id:" + id }

// FindTask locates a task by exact ID, exact case-insensitive Name, exact WindowID,
// or unique prefix of ID or Name.
func (registry *Registry) FindTask(query string) (*Task, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, fmt.Errorf("task identifier required")
	}
	if id, ok := strings.CutPrefix(q, "id:"); ok {
		if t := registry.Tasks[id]; t != nil {
			return t, nil
		}
		return nil, fmt.Errorf("task %q no longer exists", id)
	}
	if t, ok := registry.Tasks[q]; ok && t != nil {
		return t, nil
	}
	var nameMatches, winMatches, prefixMatches []*Task
	ql := strings.ToLower(q)
	for _, t := range registry.Tasks {
		if t == nil {
			continue
		}
		if t.Name != "" && strings.EqualFold(t.Name, q) {
			nameMatches = append(nameMatches, t)
			continue
		}
		if t.WindowID != "" && t.WindowID == q {
			winMatches = append(winMatches, t)
			continue
		}
		if strings.HasPrefix(strings.ToLower(t.ID), ql) || (t.Name != "" && strings.HasPrefix(strings.ToLower(t.Name), ql)) {
			prefixMatches = append(prefixMatches, t)
		}
	}
	for _, group := range [][]*Task{nameMatches, winMatches, prefixMatches} {
		if len(group) == 1 {
			return group[0], nil
		}
		if len(group) > 1 {
			// Prefer the single active match if unambiguous.
			var active []*Task
			for _, t := range group {
				if t.Status == TaskStatusActive {
					active = append(active, t)
				}
			}
			if len(active) == 1 {
				return active[0], nil
			}
			ids := make([]string, 0, len(group))
			for _, t := range group {
				ids = append(ids, t.ID)
			}
			sort.Strings(ids)
			return nil, fmt.Errorf("ambiguous task %q matches: %s", q, strings.Join(ids, ", "))
		}
	}
	return nil, fmt.Errorf("task %q not found", q)
}

// preferTask keeps tab ownership deterministic even across equal timestamps
// in snapshots from older clients. Use the manager's UpdatedAt/ID ordering.
func preferTask(t, current *Task) bool {
	if current == nil {
		return true
	}
	if (t.Status == TaskStatusActive) != (current.Status == TaskStatusActive) {
		return t.Status == TaskStatusActive
	}
	if !t.UpdatedAt.Equal(current.UpdatedAt) {
		return t.UpdatedAt.After(current.UpdatedAt)
	}
	return t.ID < current.ID
}

// FindTaskByWindow finds the task bound to (sessionID, windowID), preferring active over closed.
func (registry *Registry) FindTaskByWindow(sessionID, windowID string) *Task {
	if windowID == "" {
		return nil
	}
	var best *Task
	for _, t := range registry.Tasks {
		if t == nil || t.WindowID != windowID {
			continue
		}
		if sessionID != "" && t.SessionID != sessionID {
			continue
		}
		if preferTask(t, best) {
			best = t
		}
	}
	return best
}

// Clone detaches the panes as well as the task value.
func (t *Task) Clone() *Task {
	if t == nil {
		return nil
	}
	cp := *t
	cp.Panes = slices.Clone(t.Panes)
	return &cp
}

// TaskKey supports snapshots from before task IDs were recorded separately.
func (agent *Agent) TaskKey() string {
	if agent == nil {
		return ""
	}
	if agent.TaskID != "" {
		return agent.TaskID
	}
	return agent.Task
}

// SameTask includes historical results after a restore. Only a stable
// ID can carry a record across windows. Legacy records require the same tab.
func (member *Agent) SameTask(record *Agent) bool {
	if member == nil || record == nil {
		return false
	}
	if member.TaskID != "" && record.TaskID != "" {
		return member.TaskID == record.TaskID
	}
	return member.Session == record.Session && member.Window == record.Window &&
		member.Project == record.Project && member.Root == record.Root && member.TaskKey() == record.TaskKey()
}

func (agent *Agent) SameRoom(peer *Agent) bool {
	return agent != nil && peer != nil && !agent.Released && !peer.Released &&
		agent.Session == peer.Session && agent.Window == peer.Window &&
		agent.Project == peer.Project && agent.TaskKey() == peer.TaskKey()
}

// IncludesMessage checks the task saved at enqueue time. The original
// recipient is a fallback only for a legacy record without stable IDs.
func (agent *Agent) IncludesMessage(msg Message, recipient *Agent) bool {
	if agent == nil {
		return false
	}
	if agent.TaskID != "" && msg.TaskID != "" {
		return agent.TaskID == msg.TaskID
	}
	return agent.SameTask(recipient)
}
