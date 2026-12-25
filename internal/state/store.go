package state

import (
	"encoding/json"
	"fmt"
	"github.com/gofrs/flock"
	"github.com/smarticen/rex-ade/internal/rex"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	TaskStatusActive   = "active"
	TaskStatusClosed   = "closed"
	TaskStatusArchived = "archived"
)

type Agent struct {
	SubmittedAt                                                            time.Time
	Parent, Assignment                                                     string
	Block, Session, Window, Project, Root, Task, Alias, Lifecycle, Harness string
	TaskID                                                                 string `json:"TaskID,omitempty"`
	PaneToken                                                              string `json:"PaneToken,omitempty"`
	AgentSessionID                                                         string `json:"AgentSessionID,omitempty"`
	Model                                                                  string `json:"Model,omitempty"`
	Reasoning                                                              string `json:"Reasoning,omitempty"`
	Permission                                                             string `json:"Permission,omitempty"`
	WorkDir                                                                string `json:"WorkDir,omitempty"`
	Repo                                                                   string `json:"Repo,omitempty"`
	BoardBlock                                                             string `json:"BoardBlock,omitempty"`
	BoardRatio                                                             int    `json:"BoardRatio,omitempty"`
	Lead, Manual, Released, Awaiting                                       bool
	Phase, Result                                                          string
	Updated                                                                time.Time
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
	Group                                                               string
	TaskID                                                              string `json:"TaskID,omitempty"`
	Mode                                                                string `json:"Mode,omitempty"` // "", "auto", "steer", "queue"
	ID, FromBlock, FromAlias, ToBlock, ToAlias, Body, InReplyTo, Status string
	ExpectReply                                                         bool
	CreatedAt                                                           time.Time
}

// TaskLayout captures the layout geometry of a task tab so it can be restored accurately.
type TaskLayout struct {
	ShowBoard       bool    `json:"show_board"`
	BoardBlock      string  `json:"board_block,omitempty"`
	BoardRatio      int     `json:"board_ratio,omitempty"`
	KeepShell       bool    `json:"keep_shell,omitempty"`
	LeadWorkerRatio float64 `json:"lead_worker_ratio,omitempty"`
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

// ResumablePanes returns lead first followed by workers ordered by creation order.
// When includeClosed is false, panes closed individually while the tab remained open are skipped.
func (t *Task) ResumablePanes(includeClosed bool) []TaskPane {
	if t == nil || len(t.Panes) == 0 {
		return nil
	}
	var out []TaskPane
	for _, p := range t.Panes {
		if !includeClosed && p.Closed {
			continue
		}
		out = append(out, p)
	}
	// Safety fallback: if somehow every pane was marked closed, preserve the lead pane.
	if len(out) == 0 {
		for _, p := range t.Panes {
			if p.Lead {
				out = append(out, p)
				break
			}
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

// ActivePaneCount counts panes that were not closed individually prior to tab close.
func (t *Task) ActivePaneCount() int {
	if t == nil {
		return 0
	}
	n := 0
	for _, p := range t.Panes {
		if !p.Closed {
			n++
		}
	}
	return n
}

// LinkedSessionCount returns (linked, total) over non-closed panes.
func (t *Task) LinkedSessionCount() (int, int) {
	if t == nil {
		return 0, 0
	}
	linked, total := 0, 0
	for _, p := range t.Panes {
		if p.Closed {
			continue
		}
		total++
		if p.AgentSessionID != "" {
			linked++
		}
	}
	return linked, total
}

type Registry struct {
	Agents   map[string]*Agent
	Sessions map[string]string
	Tasks    map[string]*Task `json:"Tasks,omitempty"`
	Messages []Message
	Results  []Agent
	path     string
	lock     *flock.Flock
}

// NextTaskID returns base if unused, otherwise base-2, base-3, ...
func (registry *Registry) NextTaskID(base string) string {
	base = strings.TrimSpace(base)
	if base == "" {
		base = "task"
	}
	if _, exists := registry.Tasks[base]; !exists {
		return base
	}
	for i := 2; ; i++ {
		cand := fmt.Sprintf("%s-%d", base, i)
		if _, exists := registry.Tasks[cand]; !exists {
			return cand
		}
	}
}

// FindTask locates a task by exact ID, exact case-insensitive Name, exact WindowID,
// or unique prefix of ID or Name.
func (registry *Registry) FindTask(query string) (*Task, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, fmt.Errorf("task identifier required")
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
		if t.Status == TaskStatusActive {
			return t
		}
		if best == nil || t.UpdatedAt.After(best.UpdatedAt) {
			best = t
		}
	}
	return best
}

func (registry *Registry) FinishTurn(agent *Agent, phase, detail string) error {
	if phase == "accepted" && agent.Lifecycle == "teammate" && (agent.Phase == "completed" || agent.Phase == "failed") {
		agent.Phase = "ready"
	}
	if err := agent.Transition(phase, detail); err != nil {
		return err
	}
	if phase == "completed" || phase == "failed" {
		registry.Results = append(registry.Results, *agent)
	}
	return nil
}
func (registry *Registry) Pending(id string) *Message {
	for index := range registry.Messages {
		msg := &registry.Messages[index]
		if msg.ToBlock == id && msg.Status != "submitted" && msg.Status != "cancelled" {
			return msg
		}
	}
	return nil
}
func Open(root string) (*Registry, error) {
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	registry := &Registry{Agents: map[string]*Agent{}, Sessions: map[string]string{}, Tasks: map[string]*Task{}, path: filepath.Join(root, "registry.json"), lock: flock.New(filepath.Join(root, "registry.lock"))}
	if err := registry.lock.Lock(); err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(registry.path)
	if os.IsNotExist(err) {
		return registry, nil
	}
	if err == nil {
		err = json.Unmarshal(raw, registry)
	}
	if err == nil && (registry.Agents == nil || registry.Sessions == nil) {
		err = fmt.Errorf("invalid registry")
	}
	if registry.Tasks == nil {
		registry.Tasks = map[string]*Task{}
	}
	for id, agent := range registry.Agents {
		if agent == nil || id != agent.Block || id == "" || agent.Window == "" || agent.Session == "" || agent.Alias == "" {
			err = fmt.Errorf("invalid agent record %q", id)
		}
	}
	if err != nil {
		registry.Close()
		return nil, err
	}
	return registry, nil
}
func (registry *Registry) Close()      { registry.lock.Unlock() }
func (registry *Registry) Save() error { return Write(registry.path, registry) }

// BindAgentSession persists a runtime-discovered native agent session ID (e.g. from CODEX_THREAD_ID)
// onto the matching active Agent and its TaskPane. It returns (false, nil) when already bound or ignored.
func BindAgentSession(root, blockID, sessionID string) (bool, error) {
	if root == "" || blockID == "" || sessionID == "" {
		return false, nil
	}
	registry, err := Open(root)
	if err != nil {
		return false, err
	}
	defer registry.Close()

	agent := registry.Agents[blockID]
	if agent == nil || agent.Released {
		return false, nil
	}
	dirty := false
	if agent.AgentSessionID != sessionID {
		agent.AgentSessionID = sessionID
		dirty = true
	}
	var task *Task
	if agent.TaskID != "" {
		task = registry.Tasks[agent.TaskID]
	}
	if task == nil {
		task = registry.FindTaskByWindow(agent.Session, agent.Window)
	}
	if task != nil {
		for i := range task.Panes {
			if task.Panes[i].BlockID == blockID && task.Panes[i].AgentSessionID != sessionID {
				task.Panes[i].AgentSessionID = sessionID
				task.UpdatedAt = time.Now().UTC()
				dirty = true
			}
		}
	}
	if !dirty {
		return false, nil
	}
	if err := registry.Save(); err != nil {
		return false, err
	}
	return true, nil
}
func Write(path string, value any) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".ade-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	err = json.NewEncoder(file).Encode(value)
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(file.Name(), path)
}
