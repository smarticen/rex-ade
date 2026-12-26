package layout

import (
	"fmt"
	"os"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/team"
)

// Scheduler orchestrates Project Sessions, Task Tabs, and Sidebar Pane Slots in Rex.
type Scheduler struct {
	Client   rex.Client
	Paths    config.Paths
	Registry *config.HarnessRegistry
	Warn     func(error) // optional nonfatal post-commit feedback
}

// OpenProjectResult summarizes the Rex session bound to a project.
type OpenProjectResult struct {
	Project  config.ProjectRecord
	Session  rex.Session
	Created  bool
	FocusErr error
}

// EnsureProject opens or reuses a project without changing the selected session.
func (s *Scheduler) EnsureProject(root string) (OpenProjectResult, error) {
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return OpenProjectResult{}, fmt.Errorf("project directory %q is unavailable", root)
	}
	rec, err := s.Paths.RegisterProject(root)
	if err != nil {
		return OpenProjectResult{}, err
	}
	return s.projectSession(rec)
}

// OpenProject also asks the invoking app to select the resulting session.
func (s *Scheduler) OpenProject(root string) (OpenProjectResult, error) {
	res, err := s.EnsureProject(root)
	if err == nil {
		res.FocusErr = s.Client.FocusSession(res.Session.ID)
	}
	return res, err
}

func (s *Scheduler) warn(err error) {
	if err != nil && s.Warn != nil {
		s.Warn(err)
	}
}

func (s *Scheduler) projectSession(rec config.ProjectRecord) (OpenProjectResult, error) {
	unlock, err := state.LockOperation(s.Paths.StateDir, "session")
	if err != nil {
		return OpenProjectResult{}, err
	}
	defer unlock()
	reg, err := state.Snapshot(s.Paths.StateDir)
	if err != nil {
		return OpenProjectResult{}, err
	}
	sessions, err := s.Client.ListSessions()
	if err != nil {
		return OpenProjectResult{}, err
	}
	for _, ses := range sessions {
		if ses.ID != "" && ses.ID == reg.Sessions[rec.Root] {
			return OpenProjectResult{Project: rec, Session: ses}, nil
		}
	}
	ses, err := s.Client.CreateSession(rec.SessionLabel, rec.Root)
	if err != nil {
		return OpenProjectResult{}, err
	}
	if ses.ID == "" {
		return OpenProjectResult{}, fmt.Errorf("missing Rex session ID")
	}
	err = state.Update(s.Paths.StateDir, func(reg *state.Registry) error {
		reg.Sessions[rec.Root] = ses.ID
		return nil
	})
	return OpenProjectResult{Project: rec, Session: ses, Created: true}, err
}

// TaskResult describes a newly created task tab and its lead agent block.
type TaskResult struct {
	TaskID          string
	Window          rex.Window
	BoardBlock      rex.Block
	LeadBlock       rex.Block
	LeadCommand     []string
	ContextFile     string
	TeamFile        string
	ProjectTeamFile string
	TaskTeamFile    string
	TeamScope       team.Scope
	WorkDir         string
	FocusErr        error
	ColdStart       bool // true when launched without a pre-existing team.md
}

// DefaultLead chooses the same installed harness when creating a blank tab
// and bootstrapping a team from the CLI.
func DefaultLead(reg *config.HarnessRegistry) (team.Member, error) {
	preferred := []string{"codex", "claude", "pi", "agy", "dsh", "opencode"}
	makeMember := func(h config.Harness) team.Member {
		perm := h.DefaultPerm
		if perm == "" {
			perm = "full"
		}
		return team.Member{
			Name:       "lead",
			Harness:    h.Name,
			Model:      "default",
			Reasoning:  h.DefaultReason,
			Permission: perm,
			Lifecycle:  "teammate",
			Worktree:   "inherit",
			Role:       "Primary lead & dynamic team author",
		}
	}
	// A blank tab requires a way to pass the team instructions.
	for _, name := range preferred {
		if st, err := reg.CheckInstalled(name); err == nil && st.Installed {
			h := st.Harness
			if h.SupportsContext() {
				return makeMember(h), nil
			}
		}
	}
	return team.Member{}, fmt.Errorf("no installed lead harness with startup context support (default: codex, claude, pi)")
}
