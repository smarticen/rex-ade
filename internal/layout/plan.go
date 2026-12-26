package layout

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/session"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/team"
)

// A plan contains no live Rex handles other than the optional launch anchor.
// Start, task new and resume all materialize it through the same transaction.
type taskPlan struct {
	task          *state.Task
	before        *state.Task // non-nil for a restore
	fresh         bool        // user explicitly requested new conversations
	anchor        rex.Block   // empty to create a new window
	existing      []rex.Block
	team          team.Resolved
	boardTeamFile string
	panes         []panePlan // lead first
}

type panePlan struct {
	state.TaskPane
	command  []string
	env      map[string]string
	prompt   string // only newly created contexts are written
	resumed  bool
	fallback string
}

func (s *Scheduler) paneEnv(rec config.ProjectRecord, taskID string, resolved team.Resolved, p state.TaskPane) map[string]string {
	return map[string]string{
		"REX_ADE_CONFIG_DIR":        s.Paths.ConfigDir,
		"REX_ADE_STATE_DIR":         s.Paths.StateDir,
		"REX_ADE_ROOT":              rec.Root,
		"REX_ADE_PROJECT":           rec.Key,
		"REX_ADE_TEAM_FILE":         resolved.Path,
		"REX_ADE_PROJECT_TEAM_FILE": resolved.ProjectPath,
		"REX_ADE_TASK_TEAM_FILE":    resolved.SessionPath,
		"REX_ADE_TEAM_SCOPE":        resolved.EnvScope(),
		"REX_ADE_SKILL":             s.Paths.SkillFile,
		"REX_ADE_REPOS":             strings.Join(rec.Repos, ","),
		"REX_ADE_TASK":              taskID,
		"REX_ADE_ROLE":              cmp.Or(strings.TrimPrefix(p.Alias, "@"), p.Member),
		"REX_ADE_LIFECYCLE":         p.Lifecycle,
	}
}

func (s *Scheduler) planPane(rec config.ProjectRecord, t *state.Task, resolved team.Resolved, p state.TaskPane) panePlan {
	if h, ok := s.Registry.Resolve(p.Harness); ok {
		p.Harness, p.Permission = h.Name, h.Permission(p.Permission)
	}
	p.Lifecycle = cmp.Or(p.Lifecycle, "teammate")
	p.WorkDir = cmp.Or(p.WorkDir, t.WorkDir, rec.Root)
	return panePlan{TaskPane: p, env: s.paneEnv(rec, t.ID, resolved, p)}
}

func (s *Scheduler) buildCommand(p *panePlan) error {
	cmd, err := s.Registry.BuildCommandWithOptions(config.CommandOptions{
		Harness: p.Harness, Model: p.Model, Reasoning: p.Reasoning, Permission: p.Permission,
		ContextText: p.prompt, ContextFile: p.ContextFile, SessionID: p.AgentSessionID, Resume: p.resumed,
	})
	if err != nil {
		return fmt.Errorf("build %s command for %s: %w", p.Harness, p.Alias, err)
	}
	p.command = appendHarnessAccessDirs(cmd, p.Harness, p.Permission, s.Paths)
	return nil
}

func (s *Scheduler) prepareFresh(p *panePlan, prompt string) error {
	p.resumed = false
	p.AgentSessionID, p.PaneToken = session.Prepare(p.Harness, s.Paths.SessionsDir, p.env["REX_ADE_TASK"], p.Alias)
	p.ContextFile = ""
	if p.ReviewOnly && !strings.Contains(prompt, reviewInstruction) {
		prompt = strings.TrimSpace(prompt + " " + reviewInstruction)
	}
	if prompt != "" {
		p.prompt = replacePaneMarker(prompt, p.PaneToken)
		// A failed restore must not overwrite a previous conversation's marker.
		name := fmt.Sprintf("%s-%s-%s.md", p.env["REX_ADE_PROJECT"], config.SanitizeSlug(p.Alias), p.PaneToken)
		p.ContextFile = filepath.Join(s.Paths.ContextDir, name)
	}
	return s.buildCommand(p)
}

func (p panePlan) writeContext() error {
	if p.prompt == "" {
		return nil
	}
	f, err := os.OpenFile(p.ContextFile, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(p.prompt)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(p.ContextFile)
	}
	return err
}

// agentFor derives the live record from the same fields used for resume.
func agentFor(t *state.Task, p state.TaskPane, now time.Time) *state.Agent {
	a := &state.Agent{
		Project: t.Project, Root: t.Root, Task: t.ID, TaskID: t.ID,
		Session: t.SessionID, Window: t.WindowID, Block: p.BlockID,
		PaneToken: p.PaneToken, AgentSessionID: p.AgentSessionID,
		Model: p.Model, Reasoning: p.Reasoning, Permission: p.Permission, ReviewOnly: p.ReviewOnly,
		WorkDir: p.WorkDir, Repo: p.Repo, Alias: p.Alias, Lead: p.Lead,
		Manual: t.Manual, Lifecycle: p.Lifecycle, Harness: p.Harness,
		Phase: "ready", Updated: now,
	}
	if p.Lead && t.Layout.ShowBoard {
		a.BoardBlock = t.Layout.BoardBlock
		a.BoardRatio = t.Layout.BoardRatio
	}
	return a
}

func memberPane(m team.Member, alias, dir string, lead bool) state.TaskPane {
	return state.TaskPane{
		Alias: alias, Member: m.Name, Lead: lead, Harness: m.Harness,
		Model: m.Model, Reasoning: m.Reasoning, Permission: m.Permission, ReviewOnly: m.Readonly || (!lead && m.Name == "reviewer"),
		Lifecycle: m.Lifecycle, Repo: m.Repo, WorkDir: dir,
	}
}

func (s *Scheduler) loadRoster(resolved team.Resolved) (*team.Team, error) {
	tm, err := team.Load(resolved.Path)
	if err != nil {
		return nil, fmt.Errorf("load team.md (%s): %w", resolved.Path, err)
	}
	if issues := tm.Validate(s.Registry); len(issues) > 0 {
		return nil, fmt.Errorf("invalid team.md (%s): %s", resolved.Path, issues[0].String())
	}
	return tm, nil
}
