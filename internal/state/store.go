package state

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gofrs/flock"
)

type Registry struct {
	Agents   map[string]*Agent
	Sessions map[string]string
	Tasks    map[string]*Task `json:"Tasks,omitempty"`
	Messages []Message
	Results  []Agent
	path     string
	lock     *flock.Flock
	migrated bool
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

// Snapshot reads the last committed registry without taking the writer lock.
// Write replaces registry.json atomically, so a reader never sees a partial save.
// The returned registry is detached and cannot be saved.
func Snapshot(root string) (*Registry, error) {
	if root == "" {
		return nil, fmt.Errorf("empty state directory")
	}
	reg := &Registry{path: filepath.Join(root, "registry.json")}
	raw, err := os.ReadFile(reg.path)
	if os.IsNotExist(err) {
		reg.Agents = make(map[string]*Agent)
		reg.Sessions = make(map[string]string)
		reg.Tasks = make(map[string]*Task)
		return reg, nil
	}
	if err != nil {
		return nil, err
	}
	if !utf8.Valid(raw) {
		return nil, fmt.Errorf("read %s: invalid UTF-8", reg.path)
	}
	if err := json.Unmarshal(raw, reg); err != nil {
		return nil, fmt.Errorf("read %s: %w", reg.path, err)
	}
	if reg.Tasks == nil {
		reg.Tasks = map[string]*Task{}
	}
	if err := reg.validate(); err != nil {
		return nil, err
	}
	reg.migrated = reg.migrateLegacy()
	return reg, nil
}

// Guard both ends of the transaction. A bad update must not replace the last
// usable snapshot with a file the next command cannot open.
func (reg *Registry) validate() error {
	if reg.Agents == nil || reg.Sessions == nil {
		return fmt.Errorf("invalid registry")
	}
	for id, agent := range reg.Agents {
		if agent == nil || id != agent.Block || id == "" || agent.Window == "" || agent.Session == "" || agent.Alias == "" {
			return fmt.Errorf("invalid agent record %q", id)
		}
	}
	for id, t := range reg.Tasks {
		if id == "" || t == nil || t.ID != id {
			return fmt.Errorf("invalid task record %q", id)
		}
		switch t.Status {
		case TaskStatusActive, TaskStatusClosed, TaskStatusArchived, "inactive":
		default:
			return fmt.Errorf("invalid status for task %q", id)
		}
	}
	return nil
}

// Open starts a write transaction. Always defer Close, including on Save errors.
func Open(root string) (*Registry, error) {
	return OpenContext(context.Background(), root)
}

// OpenContext allows a foreground command to abandon a queued write before
// acquiring the lock. Once acquired, the caller owns the short transaction.
func OpenContext(ctx context.Context, root string) (*Registry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	lock := flock.New(filepath.Join(root, "registry.lock"))
	if ctx.Done() == nil {
		if err := lock.Lock(); err != nil {
			return nil, err
		}
	} else {
		ok, err := lock.TryLockContext(ctx, 15*time.Millisecond)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, fmt.Errorf("could not acquire registry lock")
		}
	}
	if err := ctx.Err(); err != nil {
		_ = lock.Unlock()
		return nil, err
	}
	reg, err := Snapshot(root)
	if err != nil {
		_ = lock.Unlock()
		return nil, err
	}
	reg.lock = lock
	return reg, nil
}

func (registry *Registry) Close() {
	if registry.lock != nil {
		_ = registry.lock.Unlock()
		registry.lock = nil
	}
}

func (registry *Registry) Save() error {
	if registry.lock == nil {
		return fmt.Errorf("cannot save a detached registry")
	}
	if err := registry.validate(); err != nil {
		return err
	}
	if err := Write(registry.path, registry); err != nil {
		return err
	}
	registry.migrated = false
	return nil
}

// Update runs a short local transaction. External probes belong outside fn.
func Update(root string, fn func(*Registry) error) error {
	reg, err := Open(root)
	if err != nil {
		return err
	}
	defer reg.Close()
	if err := fn(reg); err != nil {
		return err
	}
	return reg.Save()
}

// BindAgentSession persists a runtime-discovered native agent session ID (e.g. from CODEX_THREAD_ID)
// onto the matching active Agent and its TaskPane. It returns (false, nil) when already bound or ignored.
func BindAgentSession(root, blockID, sessionID string) (bool, error) {
	if root == "" || blockID == "" || sessionID == "" {
		return false, nil
	}
	snapshot, err := Snapshot(root)
	if err != nil {
		return false, err
	}
	eligible := func(a *Agent) bool { return a != nil && !a.Released && strings.EqualFold(a.Harness, "codex") }
	if a := snapshot.Agents[blockID]; !eligible(a) || a.AgentSessionID == sessionID {
		return false, nil
	}
	reg, err := Open(root)
	if err != nil {
		return false, err
	}
	defer reg.Close()
	a := reg.Agents[blockID]
	if !eligible(a) || a.AgentSessionID == sessionID {
		return false, nil
	}
	t := reg.Tasks[a.TaskKey()]
	if t == nil && a.TaskID == "" {
		t = reg.FindTaskByWindow(a.Session, a.Window)
	}
	if t == nil || t.Status != TaskStatusActive || !t.Owns(a) || t.WindowID != a.Window || t.SessionID != a.Session {
		return false, nil
	}
	for i, p := range t.Panes {
		if p.BlockID != blockID || p.Closed || p.PaneToken != a.PaneToken || !strings.EqualFold(p.Harness, "codex") {
			continue
		}
		for _, other := range reg.Tasks {
			for _, q := range other.Panes {
				if q.BlockID != blockID && q.AgentSessionID == sessionID {
					return false, nil
				}
			}
		}
		a.AgentSessionID = sessionID
		t.Panes[i].AgentSessionID = sessionID
		t.UpdatedAt = time.Now().UTC()
		if err := reg.Save(); err != nil {
			return false, err
		}
		return true, nil
	}
	return false, nil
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

// LockOperation serializes a multi-step operation independently of registry
// writes. An OS lock is released on process exit, including a failed launch.
func LockOperation(root, name string) (func(), error) {
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	l := flock.New(filepath.Join(root, name+".lock"))
	if err := l.Lock(); err != nil {
		return nil, err
	}
	return func() { _ = l.Unlock() }, nil
}

// TryLockOperation never waits behind an in-flight terminal submission. The
// caller may retry later, or report a busy target to a manual operator.
func TryLockOperation(root, name string) (unlock func(), acquired bool, err error) {
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, false, err
	}
	l := flock.New(filepath.Join(root, name+".lock"))
	ok, err := l.TryLock()
	if err != nil || !ok {
		return nil, false, err
	}
	return func() { _ = l.Unlock() }, true, nil
}
