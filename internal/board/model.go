package board

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/team"
)

// RepoInfo describes a Git repository (or non-Git workspace directory) shown on the board.
type RepoInfo struct {
	Name        string   `json:"name"`
	Path        string   `json:"path,omitempty"`
	Branch      string   `json:"branch,omitempty"`
	ActiveRoles []string `json:"active_roles,omitempty"`
}

// MemberStatus captures a single member defined in team.md and/or active in the current tab.
type MemberStatus struct {
	Name      string            `json:"name"`
	Alias     string            `json:"alias"`
	Lead      bool              `json:"lead,omitempty"`
	Active    bool              `json:"active"`
	Harness   string            `json:"harness,omitempty"`
	Repo      string            `json:"repo,omitempty"`
	Readonly  bool              `json:"readonly,omitempty"`
	Role      string            `json:"role,omitempty"`
	Phase     string            `json:"phase,omitempty"`
	RexStatus rex.ProgramStatus `json:"rex_status,omitempty"`
	Pending   int               `json:"pending,omitempty"`
	BlockID   string            `json:"block_id,omitempty"`
	Lifecycle string            `json:"lifecycle,omitempty"`
}

// WorkflowEdge represents one collaboration route annotated with live tab status.
type WorkflowEdge struct {
	From          string `json:"from"`
	To            string `json:"to"`
	Bidirectional bool   `json:"bidirectional,omitempty"`
	Label         string `json:"label,omitempty"`
	Active        bool   `json:"active"`
	Recent        bool   `json:"recent,omitempty"`
}

// ActivityItem captures a recent collaboration message in the current tab.
type ActivityItem struct {
	From      string    `json:"from"`
	To        string    `json:"to"`
	Body      string    `json:"body"`
	Group     bool      `json:"group,omitempty"`
	Status    string    `json:"status,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// Snapshot is a point-in-time view rendered by the workflow board pane.
type Snapshot struct {
	ProjectName      string         `json:"project_name"`
	Root             string         `json:"root"`
	SessionID        string         `json:"session_id,omitempty"`
	WindowID         string         `json:"window_id,omitempty"`
	TaskSlug         string         `json:"task_slug,omitempty"`
	TeamSource       string         `json:"team_source"`
	TeamScope        string         `json:"team_scope,omitempty"`
	TeamFile         string         `json:"team_file,omitempty"`
	TeamError        string         `json:"team_error,omitempty"`
	WorkflowInferred bool           `json:"workflow_inferred,omitempty"`
	Repos            []RepoInfo     `json:"repos"`
	Members          []MemberStatus `json:"members"`
	Workflow         []WorkflowEdge `json:"workflow"`
	Recent           []ActivityItem `json:"recent,omitempty"`
	ActiveCount      int            `json:"active_count"`
	TotalCount       int            `json:"total_count"`
	UpdatedAt        time.Time      `json:"updated_at"`
}

// CollectOptions configures snapshot gathering.
type CollectOptions struct {
	Paths     config.Paths
	Registry  *config.HarnessRegistry
	Client    rex.Client
	Root      string
	SessionID string
	WindowID  string
	TeamFile  string
	TaskSlug  string
	Now       func() time.Time
	GitBranch func(dir string) string
}

// Collect builds a live Snapshot without holding the state lock across external calls.
func Collect(opts CollectOptions) Snapshot {
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	branchFn := opts.GitBranch
	if branchFn == nil {
		branchFn = detectGitBranch
	}

	root := opts.Root
	if root == "" {
		if wd, err := os.Getwd(); err == nil {
			root = wd
		}
	}
	if resolved, err := config.ResolveProjectRoot(root); err == nil {
		root = resolved
	}

	snap := Snapshot{
		ProjectName: filepath.Base(root),
		Root:        root,
		SessionID:   opts.SessionID,
		WindowID:    opts.WindowID,
		TaskSlug:    opts.TaskSlug,
		UpdatedAt:   nowFn(),
	}
	if snap.ProjectName == "" || snap.ProjectName == "." || snap.ProjectName == string(filepath.Separator) {
		snap.ProjectName = "workspace"
	}

	var tabAgents []*state.Agent
	agentByID := map[string]*state.Agent{}
	pendingByBlock := map[string]int{}
	var messages []state.Message
	var activeTask *state.Task
	var activeTaskID string

	if opts.Paths.StateDir != "" {
		if reg, err := state.Open(opts.Paths.StateDir); err == nil {
			for id, agent := range reg.Agents {
				agentByID[id] = agent
				if agent.Released {
					continue
				}
				if opts.SessionID != "" && opts.WindowID != "" {
					if agent.Session == opts.SessionID && agent.Window == opts.WindowID {
						tabAgents = append(tabAgents, agent)
					}
				} else if root == "" || agent.Root == root {
					tabAgents = append(tabAgents, agent)
				}
			}
			if opts.WindowID != "" {
				if t := reg.FindTaskByWindow(opts.SessionID, opts.WindowID); t != nil {
					cp := *t
					if len(t.Panes) > 0 {
						cp.Panes = make([]state.TaskPane, len(t.Panes))
						copy(cp.Panes, t.Panes)
					}
					activeTask = &cp
					activeTaskID = cp.ID
				}
			}
			messages = append(messages, reg.Messages...)
			reg.Close()
		}
	}

	projectKey := ""
	if activeTask != nil && activeTask.Project != "" {
		projectKey = activeTask.Project
	} else if root != "" {
		projectKey = config.ProjectKey(root)
	}
	taskID := activeTaskID
	taskTeamFile := ""
	if activeTask != nil {
		taskTeamFile = activeTask.TeamFile
	}
	if taskID == "" {
		for _, a := range tabAgents {
			if a.TaskID != "" {
				taskID = a.TaskID
				break
			}
		}
	}
	if taskID == "" {
		taskID = opts.TaskSlug
	}

	resolved, _ := team.Resolve(team.ResolveOptions{
		Paths:        opts.Paths,
		ProjectKey:   projectKey,
		TaskID:       taskID,
		TaskTeamFile: taskTeamFile,
		ExplicitFile: opts.TeamFile,
	})
	teamFile := resolved.Path
	snap.TeamFile = teamFile

	roster, source, teamErr := loadBoardTeam(teamFile)
	snap.TeamSource = source
	snap.TeamError = teamErr
	if source == "team.md" || source == "error" {
		snap.TeamScope = string(resolved.Scope)
	}

	if snap.TaskSlug == "" {
		if activeTask != nil && activeTask.DisplayName() != "" {
			snap.TaskSlug = activeTask.DisplayName()
		}
		if snap.TaskSlug == "" {
			for _, a := range tabAgents {
				if a.Lead && a.Task != "" {
					snap.TaskSlug = a.Task
					break
				}
			}
		}
		if snap.TaskSlug == "" && len(tabAgents) > 0 && tabAgents[0].Task != "" {
			snap.TaskSlug = tabAgents[0].Task
		} else if snap.TaskSlug == "" && opts.WindowID != "" {
			snap.TaskSlug = config.SanitizeSlug(opts.WindowID)
		}
	}

	liveStatus := map[string]rex.ProgramStatus{}
	liveBlockSet := map[string]bool{}
	if opts.Client != nil && opts.SessionID != "" && opts.WindowID != "" {
		if blocks, err := opts.Client.ListBlocks(opts.SessionID, opts.WindowID); err == nil {
			for _, b := range blocks {
				liveBlockSet[b.ID] = true
			}
			for _, a := range tabAgents {
				if !liveBlockSet[a.Block] {
					continue
				}
				if blk, err := opts.Client.GetBlock(a.Block); err == nil && a.Matches(blk) {
					liveStatus[a.Block] = blk.ProgramStatus
				}
			}
		}
	}

	// Passive lightweight sync: keep Task.Panes closure state, board presence, and
	// discovered native session IDs fresh while the tab is open.
	if activeTask != nil && activeTask.Status == state.TaskStatusActive && opts.Paths.StateDir != "" {
		syncBoardTask(opts.Paths.StateDir, activeTask, liveBlockSet)
	}

	tabBlockSet := map[string]bool{}
	for _, a := range tabAgents {
		tabBlockSet[a.Block] = true
	}
	for _, msg := range messages {
		if (msg.Status == "queued" || msg.Status == "uncertain") && tabBlockSet[msg.ToBlock] {
			pendingByBlock[msg.ToBlock]++
		}
	}

	// Build repo list.
	discovered := config.DiscoverRepos(root)
	if len(discovered) == 1 && discovered[0] == "." {
		snap.Repos = []RepoInfo{{
			Name:   snap.ProjectName,
			Path:   ".",
			Branch: branchFn(root),
		}}
	} else if len(discovered) > 0 {
		for _, rel := range discovered {
			snap.Repos = append(snap.Repos, RepoInfo{
				Name:   rel,
				Path:   rel,
				Branch: branchFn(filepath.Join(root, rel)),
			})
		}
	} else {
		snap.Repos = []RepoInfo{{
			Name: snap.ProjectName,
		}}
	}

	// Build active + standby members.
	activeByBase := map[string]bool{}
	activeMembers := make([]MemberStatus, 0, len(tabAgents))
	seenAliases := map[string]bool{}

	for _, a := range tabAgents {
		name := strings.TrimPrefix(a.Alias, "@")
		base := baseMemberName(name, roster.Members)
		def, found := roster.Members[base]
		if !found && a.Lead && roster.Lead != "" {
			if leadDef, ok := roster.Members[roster.Lead]; ok {
				def = leadDef
				activeByBase[strings.ToLower(roster.Lead)] = true
			}
		}
		ms := MemberStatus{
			Name:      name,
			Alias:     a.Alias,
			Lead:      a.Lead,
			Active:    true,
			Harness:   firstNonEmpty(a.Harness, def.Harness),
			Repo:      def.Repo,
			Readonly:  def.Readonly,
			Role:      def.Role,
			Phase:     a.Phase,
			RexStatus: liveStatus[a.Block],
			Pending:   pendingByBlock[a.Block],
			BlockID:   a.Block,
			Lifecycle: a.Lifecycle,
		}
		activeMembers = append(activeMembers, ms)
		seenAliases[strings.ToLower(name)] = true
		activeByBase[strings.ToLower(name)] = true
		if base != "" {
			activeByBase[strings.ToLower(base)] = true
		}
	}

	sort.Slice(activeMembers, func(i, j int) bool {
		if activeMembers[i].Lead != activeMembers[j].Lead {
			return activeMembers[i].Lead
		}
		return activeMembers[i].Alias < activeMembers[j].Alias
	})

	if len(activeMembers) > 0 {
		snap.Members = activeMembers
		snap.ActiveCount = len(activeMembers)
		snap.TotalCount = len(activeMembers)
	} else {
		if source == "team.md" {
			if def, ok := roster.Members[roster.Lead]; ok {
				snap.Members = []MemberStatus{{
					Name:      roster.Lead,
					Alias:     "@" + roster.Lead,
					Lead:      true,
					Active:    false,
					Harness:   def.Harness,
					Repo:      def.Repo,
					Readonly:  def.Readonly,
					Role:      def.Role,
					Lifecycle: def.Lifecycle,
				}}
			}
		}
		snap.ActiveCount = 0
		snap.TotalCount = len(snap.Members)
	}

	// Annotate repos with assigned active member aliases.
	for i := range snap.Repos {
		repo := &snap.Repos[i]
		if repo.Path == "" || repo.Path == "." {
			continue
		}
		for _, m := range activeMembers {
			if m.Repo == repo.Path || m.Repo == repo.Name {
				repo.ActiveRoles = append(repo.ActiveRoles, m.Alias)
			}
		}
	}

	// Build recent tab activity (up to last 6 entries, deduplicating broadcast groups).
	var recent []ActivityItem
	seenGroups := map[string]bool{}
	for i := len(messages) - 1; i >= 0 && len(recent) < 6; i-- {
		msg := messages[i]
		if !messageBelongsToTab(msg, agentByID, tabBlockSet, opts.SessionID, opts.WindowID, root, activeTaskID) {
			continue
		}
		toAlias := msg.ToAlias
		isGroup := false
		if msg.Group != "" {
			if seenGroups[msg.Group] {
				continue
			}
			seenGroups[msg.Group] = true
			toAlias = "@all"
			isGroup = true
		}
		fromAlias := msg.FromAlias
		if fromAlias == "" {
			fromAlias = "user"
		}
		recent = append(recent, ActivityItem{
			From:      fromAlias,
			To:        toAlias,
			Body:      msg.Body,
			Group:     isGroup,
			Status:    msg.Status,
			CreatedAt: msg.CreatedAt,
		})
	}
	// Reverse to chronological order (oldest -> newest).
	for i, j := 0, len(recent)-1; i < j; i, j = i+1, j-1 {
		recent[i], recent[j] = recent[j], recent[i]
	}
	snap.Recent = recent

	// Build workflow edges annotated with active & recent flags.
	var steps []team.WorkflowStep
	if source == "team.md" {
		var inferred bool
		steps, inferred = roster.EffectiveWorkflow()
		snap.WorkflowInferred = inferred
	}

	var latestFrom, latestTo string
	if len(recent) > 0 {
		last := recent[len(recent)-1]
		latestFrom = canonicalEdgeEndpoint(last.From, roster.Members)
		latestTo = canonicalEdgeEndpoint(last.To, roster.Members)
	}

	endpointVisible := func(ep string) bool {
		if len(activeMembers) == 0 {
			return ep == "user" || strings.EqualFold(ep, roster.Lead)
		}
		if ep == "user" {
			return true
		}
		if ep == "all" {
			return len(activeMembers) > 1
		}
		return activeByBase[strings.ToLower(ep)]
	}

	isRecentEdge := func(from, to string, bidirectional bool) bool {
		if latestFrom == "" || latestTo == "" {
			return false
		}
		sf := strings.ToLower(from)
		st := strings.ToLower(to)
		lf := strings.ToLower(latestFrom)
		lt := strings.ToLower(latestTo)
		return (sf == lf && st == lt) || (bidirectional && sf == lt && st == lf)
	}

	referenced := map[string]bool{}
	for _, step := range steps {
		if !endpointVisible(step.From) || !endpointVisible(step.To) {
			continue
		}
		edge := WorkflowEdge{
			From:          step.From,
			To:            step.To,
			Bidirectional: step.Bidirectional,
			Label:         step.Label,
			Active:        len(activeMembers) > 0,
			Recent:        isRecentEdge(step.From, step.To, step.Bidirectional),
		}
		snap.Workflow = append(snap.Workflow, edge)
		referenced[strings.ToLower(step.From)] = true
		referenced[strings.ToLower(step.To)] = true
	}

	leadName := roster.Lead
	for _, m := range activeMembers {
		if m.Lead {
			leadName = baseMemberName(m.Name, roster.Members)
			break
		}
	}

	if len(activeMembers) > 1 && leadName != "" {
		seenSynth := map[string]bool{}
		for _, m := range activeMembers {
			if m.Lead {
				continue
			}
			base := baseMemberName(m.Name, roster.Members)
			key := strings.ToLower(base)
			if referenced[key] || referenced[strings.ToLower(m.Name)] || seenSynth[key] {
				continue
			}
			seenSynth[key] = true
			snap.Workflow = append(snap.Workflow, WorkflowEdge{
				From:   leadName,
				To:     base,
				Label:  firstNonEmpty(m.Role, "collaborate"),
				Active: true,
				Recent: isRecentEdge(leadName, base, false),
			})
			referenced[key] = true
		}
	}

	if source == "team.md" && len(snap.Workflow) == 0 && leadName != "" {
		snap.Workflow = append(snap.Workflow, WorkflowEdge{
			From:   "user",
			To:     leadName,
			Label:  "requirements & delivery",
			Active: len(activeMembers) > 0,
			Recent: isRecentEdge("user", leadName, false),
		})
	}

	return snap
}

func syncBoardTask(stateDir string, task *state.Task, liveBlockSet map[string]bool) {
	needBlockSync := false
	liveManaged := 0
	if len(liveBlockSet) > 0 {
		for _, p := range task.Panes {
			if p.BlockID != "" && liveBlockSet[p.BlockID] {
				liveManaged++
			}
		}
		if liveManaged > 0 {
			for _, p := range task.Panes {
				if !p.Closed && p.BlockID != "" && !liveBlockSet[p.BlockID] {
					needBlockSync = true
					break
				}
			}
			if task.Layout.ShowBoard && task.Layout.BoardBlock != "" && !liveBlockSet[task.Layout.BoardBlock] {
				needBlockSync = true
			}
		}
	}

	if !needBlockSync || liveManaged == 0 {
		return
	}
	reg, err := state.Open(stateDir)
	if err != nil {
		return
	}
	defer reg.Close()
	stored := reg.Tasks[task.ID]
	if stored == nil || stored.Status != state.TaskStatusActive {
		return
	}
	dirty := false
	for i := range stored.Panes {
		p := &stored.Panes[i]
		if !p.Closed && p.BlockID != "" && !liveBlockSet[p.BlockID] {
			p.Closed = true
			if a := reg.Agents[p.BlockID]; a != nil {
				a.Released = true
			}
			dirty = true
		}
	}
	if stored.Layout.ShowBoard && stored.Layout.BoardBlock != "" && !liveBlockSet[stored.Layout.BoardBlock] {
		stored.Layout.ShowBoard = false
		dirty = true
	}
	if dirty {
		stored.UpdatedAt = time.Now().UTC()
		_ = reg.Save()
	}
}

func messageBelongsToTab(msg state.Message, agentByID map[string]*state.Agent, tabBlockSet map[string]bool, sessionID, windowID, root, taskID string) bool {
	if tabBlockSet[msg.FromBlock] || tabBlockSet[msg.ToBlock] {
		return true
	}
	if taskID != "" && msg.TaskID != "" && msg.TaskID == taskID {
		return true
	}
	for _, id := range []string{msg.FromBlock, msg.ToBlock} {
		a := agentByID[id]
		if a == nil {
			continue
		}
		if sessionID != "" && windowID != "" {
			if a.Session == sessionID && a.Window == windowID {
				return true
			}
		} else if root != "" && a.Root == root {
			return true
		}
	}
	return false
}

func canonicalEdgeEndpoint(alias string, members map[string]team.Member) string {
	s := strings.TrimPrefix(strings.TrimSpace(alias), "@")
	if strings.EqualFold(s, "user") {
		return "user"
	}
	if strings.EqualFold(s, "all") {
		return "all"
	}
	return baseMemberName(s, members)
}

func baseMemberName(name string, members map[string]team.Member) string {
	if _, ok := members[name]; ok {
		return name
	}
	for k := range members {
		if strings.EqualFold(k, name) {
			return k
		}
	}
	if idx := strings.LastIndexByte(name, '-'); idx > 0 {
		suffix := name[idx+1:]
		allDigits := len(suffix) > 0
		for i := 0; i < len(suffix); i++ {
			if suffix[i] < '0' || suffix[i] > '9' {
				allDigits = false
				break
			}
		}
		if allDigits {
			base := name[:idx]
			if _, ok := members[base]; ok {
				return base
			}
		}
	}
	return name
}

func loadBoardTeam(teamFile string) (*team.Team, string, string) {
	empty := &team.Team{Members: map[string]team.Member{}}
	if teamFile == "" {
		return empty, "blank", ""
	}
	if _, err := os.Stat(teamFile); err != nil {
		if os.IsNotExist(err) {
			return empty, "blank", ""
		}
		return empty, "error", err.Error()
	}
	tm, parseErr := team.Load(teamFile)
	if parseErr != nil {
		return empty, "error", parseErr.Error()
	}
	return tm, "team.md", ""
}

func detectGitBranch(dir string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--abbrev-ref", "HEAD")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
