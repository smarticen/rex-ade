package layout

import (
	"cmp"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/team"
)

// SpawnOptions configures a single member spawn inside a task tab.
type SpawnOptions struct {
	Parent, Assignment string
	SessionID          string
	WindowID           string
	WorkDir            string
	TaskSlug           string
	TeamFile           string
	Member             string
	Model              string // optional override
	Reasoning          string // optional override
	Permission         string // optional CLI permission override
	Lifecycle          string // optional override
	Repo               string // optional sub-repo override in multi-repo workspaces
}

// SpawnResult returns the spawned block and whether an idle/done slot was recycled.
type SpawnResult struct {
	Reused   bool
	Block    rex.Block
	Command  []string
	Recycled bool
}

// SpawnMember reuses an existing manual teammate, or reserves a new sidebar
// slot. The operation lock is separate from the registry lock used by chat.
func (s *Scheduler) SpawnMember(rec config.ProjectRecord, opts SpawnOptions) (SpawnResult, error) {
	if opts.WindowID == "" || opts.SessionID == "" {
		return SpawnResult{}, fmt.Errorf("managed task required")
	}
	unlock, err := state.LockOperation(s.Paths.StateDir, "layout")
	if err != nil {
		return SpawnResult{}, err
	}
	defer unlock()
	reg, err := state.Snapshot(s.Paths.StateDir)
	if err != nil {
		return SpawnResult{}, err
	}
	blocks, err := s.Client.ListBlocks(opts.SessionID, opts.WindowID)
	if err != nil {
		return SpawnResult{}, err
	}
	lead, workers, err := tabMembers(reg, rec, opts, blocks)
	if err != nil {
		return SpawnResult{}, err
	}
	t := reg.Tasks[lead.TaskKey()]
	if t == nil {
		t = reg.FindTaskByWindow(opts.SessionID, opts.WindowID)
	}
	if t == nil || t.Status != state.TaskStatusActive || !t.Owns(lead) {
		return SpawnResult{}, fmt.Errorf("active task required")
	}
	name := strings.TrimPrefix(strings.TrimSpace(opts.Member), "@")
	resolved, err := team.Resolve(team.ResolveOptions{Paths: s.Paths, ProjectKey: rec.Key, TaskID: t.ID, TaskTeamFile: t.TeamFile, ExplicitFile: opts.TeamFile})
	if err != nil {
		return SpawnResult{}, err
	}
	if !resolved.Exists {
		return SpawnResult{}, fmt.Errorf("no team.md found at %s (project default: %s; session override: %s) — author team.md and run 'rex-ade team validate' before spawning @%s", resolved.Path, resolved.ProjectPath, resolved.SessionPath, name)
	}
	roster, err := s.loadRoster(resolved)
	if err != nil {
		return SpawnResult{}, err
	}
	member, ok := roster.Members[name]
	if !ok {
		return SpawnResult{}, fmt.Errorf("member @%s not found in %s", name, resolved.Path)
	}
	member.Model = cmp.Or(opts.Model, member.Model)
	member.Reasoning = cmp.Or(opts.Reasoning, member.Reasoning)
	member.Permission = cmp.Or(opts.Permission, member.Permission)
	member.Lifecycle = cmp.Or(opts.Lifecycle, member.Lifecycle, "teammate")
	member.Repo = cmp.Or(opts.Repo, member.Repo)
	if issues := member.Validate(s.Registry); len(issues) > 0 {
		return SpawnResult{}, fmt.Errorf("%s", issues[0].String())
	}
	if opts.Assignment != "" && (!lead.Manual || lead.Block != opts.Parent || member.Name == roster.Lead) {
		return SpawnResult{}, fmt.Errorf("only the active lead can delegate to a worker")
	}

	alias := "@" + name
	if lead.Manual && opts.Assignment == "" {
		if opts.Lifecycle == "ephemeral" {
			return SpawnResult{}, fmt.Errorf("manual task panes use the teammate lifecycle")
		}
		member.Lifecycle = "teammate"
		for _, b := range blocks {
			if !strings.EqualFold(b.Label, alias) {
				continue
			}
			existing := reg.Agents[b.ID]
			if !existing.Matches(b) || !lead.SameRoom(existing) || existing.Lifecycle != "teammate" {
				return SpawnResult{}, fmt.Errorf("alias in use: %s", alias)
			}
			if err := checkReuse(existing, member, opts); err != nil {
				return SpawnResult{}, err
			}
			return SpawnResult{Block: b, Reused: true}, nil
		}
	}
	alias = availableAlias(alias, blocks)
	var victim string
	if limit := workerLimit(roster.Layout); len(workers) >= limit {
		for _, b := range workers {
			if s.recyclable(reg, b.ID) {
				victim = b.ID
				break
			}
		}
		if victim == "" {
			return SpawnResult{}, fmt.Errorf("sidebar slot pool full (%d/%d active workers); wait for a worker to finish or raise layout.max_panes in team.md", len(workers), limit)
		}
	}
	p, err := s.planMember(rec, t, resolved, member, alias, lead.Alias, opts)
	if err != nil {
		return SpawnResult{}, err
	}
	for _, old := range t.Panes {
		if old.Order >= p.Order {
			p.Order = old.Order + 1
		}
	}
	previous := ""
	if len(workers) > 0 {
		previous = workers[len(workers)-1].ID
	}
	anchor := rex.Block{ID: lead.Block, Label: lead.Alias, SessionID: opts.SessionID, WindowID: opts.WindowID}
	txn := creation{client: s.Client, warn: s.warn}
	defer txn.rollback()
	if err := txn.prepare(p); err != nil {
		return SpawnResult{}, err
	}
	// The CLI can create its native session before Rex returns the split.
	p.StartedAt = time.Now().UTC()
	b, err := s.Client.SplitBlock(workerRequest(anchor, previous, p))
	if err != nil {
		return SpawnResult{}, err
	}
	if err := txn.track(b, opts.SessionID, opts.WindowID, alias, blocks); err != nil {
		return SpawnResult{}, err
	}
	live, err := txn.verify(opts.SessionID, opts.WindowID, anchor)
	if err != nil {
		return SpawnResult{}, err
	}
	now := time.Now().UTC()
	p.BlockID = b.ID
	err = state.Update(s.Paths.StateDir, func(current *state.Registry) error {
		task := current.Tasks[t.ID]
		if task == nil || task.Status != state.TaskStatusActive || task.WindowID != opts.WindowID ||
			task.SessionID != opts.SessionID || !lead.SameRoom(current.Agents[lead.Block]) || current.Agents[b.ID] != nil {
			return fmt.Errorf("task changed while opening %s", alias)
		}
		current.ObserveTab(task, live, now)
		if task.Status != state.TaskStatusActive {
			return fmt.Errorf("task closed while opening %s", alias)
		}
		a := agentFor(task, p.TaskPane, now)
		if opts.Assignment != "" {
			a.Parent, a.Assignment, a.Phase = opts.Parent, opts.Assignment, "working"
		} else {
			task.UpsertPane(p.TaskPane)
			task.UpdatedAt = now
		}
		current.Agents[b.ID] = a
		return nil
	})
	if err != nil {
		return SpawnResult{}, err
	}
	txn.committed = true
	if len(workers) == 0 {
		s.resize(opts.SessionID, "horizontal", lead.Block, b.ID, 0.65)
	}
	if live[lead.BoardBlock] {
		ratio := lead.BoardRatio
		if ratio <= 0 {
			ratio = roster.Layout.EffectiveBoardRatio()
		}
		if t.Layout.KeepShell {
			s.resize(opts.SessionID, "horizontal", lead.BoardBlock, lead.Block, float64(ratio)/100/teamWidthWithShell)
		} else {
			s.resize(opts.SessionID, "horizontal", lead.BoardBlock, lead.Block, float64(ratio)/100)
		}
	}
	result := SpawnResult{Block: b, Command: p.command}
	if victim != "" {
		result.Recycled, err = s.recycle(victim)
		if err != nil {
			s.warn(fmt.Errorf("retained previous slot %s: %w", victim, err))
		}
		if result.Recycled {
			for i, w := range workers {
				if w.ID == victim {
					workers = append(workers[:i], workers[i+1:]...)
					break
				}
			}
		}
	}
	s.balanceWorkers(opts.SessionID, append(workers, b))
	return result, nil
}

// Reusing a running CLI cannot apply new launch flags. In particular, never
// present an unrestricted pane as the requested read-only teammate.
func checkReuse(a *state.Agent, m team.Member, opts SpawnOptions) error {
	var conflict string
	switch {
	case (opts.Permission != "" || m.Permission == "readonly") && a.Permission != m.Permission:
		conflict = "permission"
	case m.Readonly && !a.ReviewOnly && a.Permission != "readonly":
		conflict = "review instructions"
	case opts.Model != "" && opts.Model != a.Model:
		conflict = "model"
	case opts.Reasoning != "" && opts.Reasoning != a.Reasoning:
		conflict = "reasoning level"
	case opts.Repo != "" && opts.Repo != a.Repo:
		conflict = "repository"
	default:
		return nil
	}
	return fmt.Errorf("%s is already active with different %s", a.Alias, conflict)
}

func tabMembers(reg *state.Registry, rec config.ProjectRecord, opts SpawnOptions, blocks []rex.Block) (*state.Agent, []rex.Block, error) {
	var lead *state.Agent
	var workers []rex.Block
	for _, b := range blocks {
		a := reg.Agents[b.ID]
		if a == nil || a.Released {
			continue
		}
		if !a.Matches(b) || a.Root != rec.Root || a.Window != opts.WindowID || a.Session != opts.SessionID {
			return nil, nil, fmt.Errorf("agent identity mismatch")
		}
		if a.Lead {
			if lead != nil {
				return nil, nil, fmt.Errorf("multiple task leads")
			}
			lead = a
		} else {
			workers = append(workers, b)
		}
	}
	if lead == nil || (opts.TaskSlug != "" && opts.TaskSlug != lead.Task && opts.TaskSlug != lead.TaskID) {
		return nil, nil, fmt.Errorf("managed task lead required")
	}
	if !lead.Manual && reg.Sessions[rec.Root] != opts.SessionID {
		return nil, nil, fmt.Errorf("unmanaged session")
	}
	for _, b := range workers {
		if !lead.SameRoom(reg.Agents[b.ID]) {
			return nil, nil, fmt.Errorf("teammate belongs to another task")
		}
	}
	order := map[string]int{}
	if t := reg.Tasks[lead.TaskKey()]; t != nil {
		for _, p := range t.Panes {
			order[p.BlockID] = p.Order
		}
	}
	sort.Slice(workers, func(i, j int) bool {
		a, b := workers[i].ID, workers[j].ID
		ai, knownA := order[a]
		bi, knownB := order[b]
		if knownA != knownB {
			return knownA
		}
		if ai != bi {
			return ai < bi
		}
		return a < b
	})
	return lead, workers, nil
}

func availableAlias(base string, blocks []rex.Block) string {
	taken := map[string]bool{}
	for _, b := range blocks {
		taken[team.AliasKey(b.Label)] = true
	}
	alias := base
	for i := 2; taken[team.AliasKey(alias)]; i++ {
		alias = fmt.Sprintf("%s-%d", base, i)
	}
	return alias
}

func (s *Scheduler) planMember(rec config.ProjectRecord, t *state.Task, resolved team.Resolved, m team.Member, alias, lead string, opts SpawnOptions) (panePlan, error) {
	dir, err := roleDirectory(rec, cmp.Or(t.WorkDir, opts.WorkDir, rec.Root), t.ID, alias, m)
	if err != nil {
		return panePlan{}, err
	}
	if opts.Assignment != "" {
		m.Lifecycle = "ephemeral"
	}
	p := s.planPane(rec, t, resolved, memberPane(m, alias, dir, false))
	if opts.Assignment != "" {
		base, err := s.Registry.BuildCommand(p.Harness, p.Model, p.Reasoning, p.Permission)
		if err != nil {
			return panePlan{}, err
		}
		role := m.Role
		if p.ReviewOnly {
			role += ". " + reviewInstruction
		}
		base = appendHarnessAccessDirs(base, p.Harness, p.Permission, s.Paths)
		p.command, err = workerCommand(p.Harness, base, role, opts.Assignment)
		return p, err
	}
	prompt := ""
	if t.Manual || m.Lifecycle == "teammate" {
		prompt = fmt.Sprintf("You are %s (%s), an equal, persistent peer in this Rex tab. %s coordinates the work. Read %s. Talk directly to any member, share progress and ask questions while working. Never launch subagents or terminate after finishing. ", alias, m.Role, lead, s.Paths.SkillFile) + peerProtocol
	}
	err = s.prepareFresh(&p, prompt)
	return p, err
}

func (s *Scheduler) recyclable(reg *state.Registry, id string) bool {
	a := reg.Agents[id]
	if a == nil || a.Released || a.Lifecycle != "ephemeral" || a.Phase != "completed" || a.Result == "" || a.Awaiting || reg.Pending(id) != nil {
		return false
	}
	live, err := s.Client.GetBlock(id)
	return err == nil && a.Matches(live) && (live.ProgramStatus == rex.StatusDone || live.ProgramStatus == rex.StatusIdle)
}

func (s *Scheduler) recycle(id string) (bool, error) {
	reg, err := state.Open(s.Paths.StateDir)
	if err != nil {
		return false, err
	}
	defer reg.Close()
	// Closing is destructive. Recheck the identity and pending messages under
	// the same lock that excludes a new enqueue until the release is durable.
	if !s.recyclable(reg, id) {
		return false, nil
	}
	if err := s.Client.CloseBlock(id); err != nil {
		return false, err
	}
	a := reg.Agents[id]
	a.Released = true
	if t := reg.Tasks[a.TaskKey()]; t != nil {
		for i, p := range t.Panes {
			if p.BlockID == id {
				t.Panes[i].Closed = true
			}
		}
	}
	return true, reg.Save()
}
