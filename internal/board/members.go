package board

import (
	"cmp"
	"context"
	"sort"
	"strings"
	"time"

	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/team"
)

func (s Snapshot) inScope(a *state.Agent) bool {
	if a == nil || s.SessionID != "" && a.Session != s.SessionID || s.WindowID != "" && a.Window != s.WindowID {
		return false
	}
	return s.WindowID != "" || s.Root == "" || a.Root == s.Root
}

func (s Snapshot) tabAgents(reg *state.Registry, task *state.Task) []*state.Agent {
	var agents []*state.Agent
	for _, a := range reg.Agents {
		if !s.inScope(a) || a.Released || !currentMember(task, a) {
			continue
		}
		agents = append(agents, a)
	}
	sort.Slice(agents, func(i, j int) bool {
		a, b := agents[i], agents[j]
		if a.Lead != b.Lead {
			return a.Lead
		}
		if a.Alias != b.Alias {
			return a.Alias < b.Alias
		}
		return a.Block < b.Block
	})
	return agents
}

// An ephemeral assignment is not necessarily in the resumable pane list.
// When a pane is recorded, its closure and token are part of its identity.
func currentMember(task *state.Task, a *state.Agent) bool {
	if task == nil {
		return true
	}
	if task.Status != state.TaskStatusActive || !task.Owns(a) {
		return false
	}
	for _, pane := range task.Panes {
		if pane.BlockID == a.Block {
			return !pane.Closed && (pane.PaneToken == "" || pane.PaneToken == a.PaneToken)
		}
	}
	return true
}

// Observe one window in a single list call, then ask for status only for
// verified members. A failed list does not imply that any pane was closed.
func (s *Snapshot) observe(ctx context.Context, opts CollectOptions, t *state.Task, agents []*state.Agent) ([]*state.Agent, map[string]rex.ProgramStatus) {
	if s.SessionID == "" || s.WindowID == "" || len(agents) == 0 && (!opts.Sync || t == nil || t.Status != state.TaskStatusActive) {
		return agents, nil
	}
	if opts.Client == nil {
		s.Offline = true
		return agents, nil
	}
	blocks, err := opts.Client.ListBlocks(s.SessionID, s.WindowID)
	if err != nil {
		s.Offline = true
		return agents, nil
	}
	live := make(map[string]bool, len(blocks))
	byID := make(map[string]rex.Block, len(blocks))
	for _, b := range blocks {
		if b.SessionID != s.SessionID || b.WindowID != s.WindowID || b.ID == "" || live[b.ID] {
			s.Offline = true
			return agents, nil
		}
		live[b.ID] = true
		byID[b.ID] = b
	}
	if opts.Sync && t != nil && ctx.Err() == nil {
		if err := syncBoardTask(ctx, opts.Paths.StateDir, t, live); err != nil {
			s.StateError = err.Error()
		}
	}
	verified := agents[:0]
	statuses := make(map[string]rex.ProgramStatus, len(agents))
	reader, canRead := opts.Client.(interface{ WithStatus(rex.Block) rex.Block })
	for _, a := range agents {
		if ctx.Err() != nil {
			break
		}
		block := byID[a.Block]
		if !a.Matches(block) {
			continue
		}
		if canRead {
			block = reader.WithStatus(block)
		}
		statuses[a.Block] = block.ProgramStatus
		verified = append(verified, a)
	}
	return verified, statuses
}

func syncBoardTask(ctx context.Context, dir string, task *state.Task, live map[string]bool) error {
	if task == nil || len(task.Panes) == 0 || !task.NeedsObservation(live) {
		return nil
	}
	reg, err := state.OpenContext(ctx, dir)
	if err != nil {
		return err
	}
	defer reg.Close()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if reg.ObserveTab(task, live, time.Now().UTC()) {
		return reg.Save()
	}
	return nil
}

func (s *Snapshot) readMembers(task *state.Task, agents []*state.Agent, roster *team.Team, statuses map[string]rex.ProgramStatus, pending map[string]int) {
	ownerID := ""
	if task != nil {
		ownerID = task.ID
	}
	for _, a := range agents {
		name := strings.TrimPrefix(a.Alias, "@")
		def, ok := roster.Members[baseMemberName(name, roster.Members)]
		if !ok && a.Lead {
			def = roster.Members[roster.Lead]
		}
		permission := cmp.Or(a.Permission, def.Permission)
		repo, review := a.Repo, a.ReviewOnly
		if a.Permission == "" {
			// Old bindings lack launch settings. On current bindings an
			// empty repository means the workspace, even after a team edit.
			repo = cmp.Or(repo, def.Repo)
			review = def.Readonly
		}
		s.Members = append(s.Members, MemberStatus{
			Name: name, Alias: a.Alias, BlockID: a.Block, Lead: a.Lead, Lifecycle: a.Lifecycle,
			Active: !s.Offline, Harness: cmp.Or(a.Harness, def.Harness),
			Repo: repo, Readonly: permission == "readonly", ReviewOnly: review, Permission: permission, Role: def.Role,
			Phase: a.Phase, RexStatus: statuses[a.Block], Pending: pending[a.Block],
			taskID: a.TaskKey(), paneToken: a.PaneToken, ownerID: ownerID,
		})
	}
	if !s.Offline {
		s.ActiveCount = len(agents)
	}
	// A configured lead is a preview, never an actionable member.
	if lead, ok := roster.Members[roster.Lead]; ok && len(agents) == 0 {
		s.Members = []MemberStatus{{Name: roster.Lead, Alias: "@" + roster.Lead, Lead: true, Harness: lead.Harness,
			Repo: lead.Repo, Readonly: lead.Permission == "readonly", ReviewOnly: lead.Readonly, Permission: lead.Permission, Role: lead.Role, Lifecycle: lead.Lifecycle}}
	}
	s.TotalCount = len(s.Members)
}
