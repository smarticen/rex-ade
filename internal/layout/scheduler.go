package layout

import (
	"fmt"
	"github.com/smarticen/rex-ade/internal/state"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/session"
	"github.com/smarticen/rex-ade/internal/team"
)

// Scheduler orchestrates Project Sessions, Task Tabs, and Sidebar Pane Slots in Rex.
type Scheduler struct {
	Client   rex.Client
	Paths    config.Paths
	Registry *config.HarnessRegistry
}

// OpenProjectResult summarizes the Rex session bound to a project.
type OpenProjectResult struct {
	Project config.ProjectRecord
	Session rex.Session
	Created bool
}

// OpenProject ensures a Rex session exists for projectRoot (single-repo or multi-repo workspace).
// Each task tab opened inside the session starts as a blank group chat with its own per-task team.md.
func (s *Scheduler) OpenProject(projectRoot string) (OpenProjectResult, error) {
	rec, err := s.Paths.RegisterProject(projectRoot)
	if err != nil {
		return OpenProjectResult{}, err
	}

	registry, err := state.Open(s.Paths.StateDir)
	if err != nil {
		return OpenProjectResult{}, err
	}
	defer registry.Close()
	sessions, err := s.Client.ListSessions()
	if err != nil {
		return OpenProjectResult{}, err
	}
	for _, ses := range sessions {
		if ses.ID == registry.Sessions[rec.Root] && ses.ID != "" {
			_ = s.Client.FocusSession(ses.ID)
			return OpenProjectResult{
				Project: rec,
				Session: ses,
				Created: false,
			}, nil
		}
	}

	ses, err := s.Client.CreateSession(rec.SessionLabel, rec.Root)
	if err != nil {
		return OpenProjectResult{}, err
	}
	if ses.ID == "" {
		return OpenProjectResult{}, fmt.Errorf("missing Rex session ID")
	}
	registry.Sessions[rec.Root] = ses.ID
	if err := registry.Save(); err != nil {
		return OpenProjectResult{}, err
	}
	_ = s.Client.FocusSession(ses.ID)
	return OpenProjectResult{
		Project: rec,
		Session: ses,
		Created: true,
	}, nil
}

// TaskResult describes a newly created task tab and its lead agent block.
type TaskResult struct {
	Window      rex.Window
	BoardBlock  rex.Block
	LeadBlock   rex.Block
	LeadCommand []string
	ContextFile string
	TeamFile    string
	WorkDir     string
	WorktreeNew bool
	ColdStart   bool // true when launched without a pre-existing team.md
}

// BuildLeadContext produces a minimal pointer appended silently to the lead agent's
// startup instructions. Supports both blank group-chat tabs (no team.md yet) and
// explicitly provided team.md files, including discovered multi-repo workspace layout.
func BuildLeadContext(rec config.ProjectRecord, leadRole, teamFile, skillFile string, teamExists bool) string {
	repoInfo := ""
	if len(rec.Repos) > 1 || (len(rec.Repos) == 1 && rec.Repos[0] != ".") {
		repoInfo = fmt.Sprintf(" repos=[%s]", strings.Join(rec.Repos, ","))
	}
	if teamExists {
		return fmt.Sprintf(
			"[rex-ade] role=@%s%s team=%s (exists) skill=%s. Only read team.md and SKILL.md when you need to spawn/message teammates or update team config.",
			leadRole, repoInfo, teamFile, skillFile,
		)
	}
	return fmt.Sprintf(
		"[rex-ade] role=@%s%s blank group chat tab; team=%s (not created yet) skill=%s. Handle simple tasks directly. For complex tasks or when the user asks to create a team, read SKILL.md, run 'rex-ade doctor --json', author team.md for this task, run 'rex-ade team validate', and spawn needed teammates. Do not message newly spawned teammates until assigning concrete work.",
		leadRole, repoInfo, teamFile, skillFile,
	)
}

func (s *Scheduler) pickDefaultLead() (team.Member, error) {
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
	// First pass: prefer the first installed harness that supports startup context flags.
	for _, name := range preferred {
		if st, err := s.Registry.CheckInstalled(name); err == nil && st.Installed {
			h := st.Harness
			if h.ContextFlag != "" || h.ContextFileFlag != "" || strings.Contains(h.CmdTemplate, "{context_") {
				return makeMember(h), nil
			}
		}
	}
	// Fallback pass: first installed harness even without startup context flag.
	for _, name := range preferred {
		if st, err := s.Registry.CheckInstalled(name); err == nil && st.Installed {
			return makeMember(st.Harness), nil
		}
	}
	return team.Member{}, fmt.Errorf("no supported agent CLI installed locally (supported: codex, claude, agy, dsh, opencode, pi)")
}

// CreateTask creates a new task Tab in the project session as a blank group chat,
// optionally provisions a git worktree, and starts the default lead agent with an
// isolated per-task REX_ADE_TEAM_FILE and silent startup context.
func (s *Scheduler) CreateTask(rec config.ProjectRecord, sessionID, slug string, useWorktree bool) (TaskResult, error) {
	registry, err := state.Open(s.Paths.StateDir)
	if err != nil {
		return TaskResult{}, err
	}
	defer registry.Close()
	if sessionID == "" || registry.Sessions[rec.Root] != sessionID {
		return TaskResult{}, fmt.Errorf("unmanaged project session")
	}
	taskBase := config.SanitizeSlug(slug)
	for _, agent := range registry.Agents {
		if agent.Session == sessionID && agent.Task == taskBase && !agent.Released && agent.Lead {
			if _, err := s.Client.GetBlock(agent.Block); err == nil {
				return TaskResult{}, fmt.Errorf("task already active")
			}
		}
	}
	taskSlug := taskBase
	lead, err := s.pickDefaultLead()
	if err != nil {
		return TaskResult{}, err
	}

	if err := s.Paths.EnsureDirs(); err != nil {
		return TaskResult{}, err
	}
	taskID := registry.NextTaskID(taskSlug)
	taskTeamFile := s.Paths.TaskTeamFilePath(rec.Key, taskID)
	leadSessionID, leadPaneToken := session.Prepare(lead.Harness, s.Paths.SessionsDir, taskID, "@"+lead.Name)
	ctxText := BuildLeadContext(rec, lead.Name, taskTeamFile, s.Paths.SkillFile, false) + " " + session.FormatMarker(leadPaneToken)
	ctxFile := filepath.Join(s.Paths.ContextDir, fmt.Sprintf("%s-%s.md", rec.Key, taskID))
	if err := os.WriteFile(ctxFile, []byte(ctxText+"\n"), 0o644); err != nil {
		return TaskResult{}, err
	}

	argv, err := s.Registry.BuildCommandWithOptions(config.CommandOptions{
		Harness:     lead.Harness,
		Model:       lead.Model,
		Reasoning:   lead.Reasoning,
		Permission:  lead.Permission,
		ContextText: ctxText,
		ContextFile: ctxFile,
		SessionID:   leadSessionID,
	})
	if err != nil {
		return TaskResult{}, err
	}

	workDir := rec.Root
	wtCreated := false
	if useWorktree || lead.Worktree == "isolated" {
		if len(rec.Repos) != 1 || rec.Repos[0] != "." {
			return TaskResult{}, fmt.Errorf("task isolation requires a single Git root")
		}
		wtPath, err := ensureGitWorktree(rec.Root, taskSlug)
		if err != nil {
			return TaskResult{}, err
		}
		workDir = wtPath
		wtCreated = true
	}

	env := map[string]string{
		"REX_ADE_ROOT": rec.Root, "REX_ADE_PROJECT": rec.Key,
		"REX_ADE_TEAM_FILE": taskTeamFile,
		"REX_ADE_SKILL":     s.Paths.SkillFile,
		"REX_ADE_REPOS":     strings.Join(rec.Repos, ","),
		"REX_ADE_TASK":      taskSlug,
		"REX_ADE_ROLE":      lead.Name,
	}

	win, blk, err := s.Client.CreateWindow(sessionID, "task:"+taskSlug, workDir, argv, env)
	if err != nil {
		return TaskResult{}, err
	}
	if blk.ID == "" || win.ID == "" {
		return TaskResult{}, fmt.Errorf("missing task IDs")
	}
	if err := s.Client.SetBlockLabel(blk.ID, "@"+lead.Name); err != nil {
		return TaskResult{}, err
	}
	now := time.Now().UTC()
	registry.Agents[blk.ID] = &state.Agent{
		Project:        rec.Key,
		Root:           rec.Root,
		Task:           taskSlug,
		TaskID:         taskID,
		PaneToken:      leadPaneToken,
		AgentSessionID: leadSessionID,
		Model:          lead.Model,
		Reasoning:      lead.Reasoning,
		Permission:     lead.Permission,
		WorkDir:        workDir,
		Repo:           lead.Repo,
		Session:        sessionID,
		Window:         win.ID,
		Block:          blk.ID,
		Alias:          "@" + lead.Name,
		Lead:           true,
		Lifecycle:      "teammate",
		Harness:        lead.Harness,
		Phase:          "ready",
		Updated:        now,
	}
	registry.Tasks[taskID] = &state.Task{
		ID:        taskID,
		Name:      slug,
		Project:   rec.Key,
		Root:      rec.Root,
		WorkDir:   workDir,
		TeamFile:  taskTeamFile,
		SessionID: sessionID,
		WindowID:  win.ID,
		Manual:    false,
		Status:    state.TaskStatusActive,
		Layout: state.TaskLayout{
			ShowBoard:       false,
			LeadWorkerRatio: 0.65,
		},
		Panes: []state.TaskPane{{
			Order:          0,
			Alias:          "@" + lead.Name,
			Member:         lead.Name,
			Lead:           true,
			Harness:        lead.Harness,
			Model:          lead.Model,
			Reasoning:      lead.Reasoning,
			Permission:     lead.Permission,
			Lifecycle:      "teammate",
			Repo:           lead.Repo,
			WorkDir:        workDir,
			ContextFile:    ctxFile,
			BlockID:        blk.ID,
			PaneToken:      leadPaneToken,
			AgentSessionID: leadSessionID,
			StartedAt:      now,
		}},
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := registry.Save(); err != nil {
		return TaskResult{}, err
	}
	blk.Label = "@" + lead.Name

	return TaskResult{
		Window:      win,
		LeadBlock:   blk,
		LeadCommand: argv,
		ContextFile: ctxFile,
		TeamFile:    taskTeamFile,
		WorkDir:     workDir,
		WorktreeNew: wtCreated,
		ColdStart:   true,
	}, nil
}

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
	Permission         string // optional override (readonly|auto|full)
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

// SpawnMember launches a team.md member into a sidebar slot (enforcing max_panes by recycling done slots).
func (s *Scheduler) SpawnMember(rec config.ProjectRecord, opts SpawnOptions) (SpawnResult, error) {
	name := strings.TrimPrefix(strings.TrimSpace(opts.Member), "@")
	if opts.WindowID == "" || opts.SessionID == "" {
		return SpawnResult{}, fmt.Errorf("managed task required")
	}
	registry, err := state.Open(s.Paths.StateDir)
	if err != nil {
		return SpawnResult{}, err
	}
	defer registry.Close()
	blocks, err := s.Client.ListBlocks(opts.SessionID, opts.WindowID)
	if err != nil {
		return SpawnResult{}, err
	}
	var lead *state.Agent
	var workers []rex.Block
	for _, block := range blocks {
		agent := registry.Agents[block.ID]
		if agent == nil || agent.Released {
			continue
		}
		if !agent.Matches(block) || agent.Root != rec.Root || agent.Window != opts.WindowID || agent.Session != opts.SessionID {
			return SpawnResult{}, fmt.Errorf("agent identity mismatch")
		}
		if agent.Lead {
			lead = agent
		} else {
			workers = append(workers, block)
		}
	}
	if lead == nil || (opts.TaskSlug != "" && opts.TaskSlug != lead.Task) {
		return SpawnResult{}, fmt.Errorf("managed task lead required")
	}
	if !lead.Manual && registry.Sessions[rec.Root] != opts.SessionID {
		return SpawnResult{}, fmt.Errorf("unmanaged session")
	}
	taskID := lead.TaskID
	if taskID == "" {
		taskID = lead.Task
	}
	task := registry.Tasks[taskID]
	if task == nil {
		task = registry.FindTaskByWindow(opts.SessionID, opts.WindowID)
	}
	taskTeamFile := ""
	if task != nil {
		taskTeamFile = task.TeamFile
	}
	teamFile := firstNonEmptyStr(opts.TeamFile, taskTeamFile, s.Paths.TaskTeamFilePath(rec.Key, taskID))
	tm, err := team.Load(teamFile)
	if err != nil {
		if os.IsNotExist(err) {
			return SpawnResult{}, fmt.Errorf("no team.md found at %s — author team.md for this task (see %s) and run 'rex-ade team validate' before spawning @%s", teamFile, s.Paths.SkillFile, name)
		}
		return SpawnResult{}, fmt.Errorf("load team.md (%s): %w", teamFile, err)
	}
	if issues := tm.Validate(s.Registry); len(issues) > 0 {
		return SpawnResult{}, fmt.Errorf("invalid team.md (%s): %s", teamFile, issues[0].String())
	}
	member, ok := tm.Members[name]
	if !ok {
		return SpawnResult{}, fmt.Errorf("member @%s not found in %s", name, teamFile)
	}

	model := member.Model
	if opts.Model != "" {
		model = opts.Model
	}
	reasoning := member.Reasoning
	if opts.Reasoning != "" {
		reasoning = opts.Reasoning
	}
	permission := member.Permission
	if opts.Permission != "" {
		permission = opts.Permission
	}
	lifecycle := member.Lifecycle
	if lifecycle == "" {
		lifecycle = "teammate"
	}
	if opts.Lifecycle != "" {
		lifecycle = opts.Lifecycle
	}
	repo := member.Repo
	if opts.Repo != "" {
		repo = opts.Repo
	}

	argv, err := s.Registry.BuildCommand(member.Harness, model, reasoning, permission)
	if err != nil {
		return SpawnResult{}, err
	}

	if lifecycle != "ephemeral" && lifecycle != "teammate" {
		return SpawnResult{}, fmt.Errorf("invalid lifecycle")
	}
	if lead.Manual && opts.Assignment == "" {
		lifecycle = "teammate"
		for _, block := range blocks {
			if strings.EqualFold(block.Label, "@"+name) {
				existing := registry.Agents[block.ID]
				if !existing.Matches(block) || existing.Lifecycle != "teammate" {
					return SpawnResult{}, fmt.Errorf("alias in use: %s", block.Label)
				}
				return SpawnResult{Block: block, Reused: true}, nil
			}
		}
	}
	opts.TaskSlug = lead.Task
	maxPanes := tm.Layout.MaxPanes
	if maxPanes <= 0 {
		maxPanes = 3
	}

	var victim *rex.Block
	if len(workers) >= maxPanes {
		for i := range workers {
			agent := registry.Agents[workers[i].ID]
			if agent.Lifecycle == "ephemeral" && agent.Phase == "completed" {
				live, err := s.Client.GetBlock(agent.Block)
				if err != nil || !agent.Matches(live) {
					continue
				}
				workers[i] = live
			}
			if agent.Lifecycle == "ephemeral" && agent.Phase == "completed" && agent.Result != "" && registry.Pending(agent.Block) == nil && !agent.Awaiting && (workers[i].ProgramStatus == rex.StatusDone || workers[i].ProgramStatus == rex.StatusIdle) {
				victim = &workers[i]
				break
			}
		}
		if victim == nil {
			return SpawnResult{}, fmt.Errorf("sidebar slot pool full (%d/%d active workers); wait for a worker to finish or raise layout.max_panes in team.md", len(workers), maxPanes)
		}

	}

	direction := "right"
	anchorBlock := lead.Block
	ratio := 35
	if len(workers) > 0 {
		direction = "down"
		anchorBlock = workers[len(workers)-1].ID
		ratio = 0
	}
	boardPresent := false
	if lead.BoardBlock != "" {
		for _, block := range blocks {
			if block.ID == lead.BoardBlock {
				boardPresent = true
				break
			}
		}
	}

	cwd := opts.WorkDir
	if cwd == "" {
		cwd = rec.Root
	}
	repoRoot := rec.Root
	if repo != "" && repo != "." {
		found := false
		for _, known := range rec.Repos {
			if repo == known {
				found = true
			}
		}
		if !found {
			return SpawnResult{}, fmt.Errorf("unknown repository %q", repo)
		}
		repoRoot = filepath.Join(rec.Root, repo)
		cwd = repoRoot
	}
	alias := "@" + name
	for suffix := 2; ; suffix++ {
		used := false
		for _, block := range blocks {
			if strings.EqualFold(block.Label, alias) {
				used = true
				break
			}
		}
		if !used {
			break
		}
		alias = fmt.Sprintf("@%s-%d", name, suffix)
	}
	if member.Worktree == "isolated" {
		cwd, err = ensureGitWorktree(repoRoot, opts.TaskSlug+"-"+config.SanitizeSlug(alias))
		if err != nil {
			return SpawnResult{}, err
		}
	}
	var workerSessionID, workerPaneToken, contextPath string
	if opts.Assignment != "" {
		if !lead.Manual || lead.Block != opts.Parent || member.Name == tm.Lead {
			return SpawnResult{}, fmt.Errorf("only the active lead can delegate to a worker")
		}
		argv, err = workerCommand(member.Harness, argv, member.Role, opts.Assignment)
		if err != nil {
			return SpawnResult{}, err
		}
		lifecycle = "ephemeral"
	} else {
		workerSessionID, workerPaneToken = session.Prepare(member.Harness, s.Paths.SessionsDir, taskID, alias)
		if lead.Manual {
			prompt := fmt.Sprintf("You are %s (%s), an equal, persistent peer in this Rex tab. %s coordinates the work. Read %s. Talk directly to any member, share progress and ask questions while working. Never launch subagents or terminate after finishing. ", alias, member.Role, lead.Alias, s.Paths.SkillFile) + peerProtocol
			contextPath = filepath.Join(s.Paths.ContextDir, rec.Key+"-"+lead.Task+"-"+config.SanitizeSlug(alias)+".md")
			if member.Readonly || name == "reviewer" {
				prompt += " Review only. Do not modify project files."
			}
			prompt += " " + session.FormatMarker(workerPaneToken)
			if err := os.WriteFile(contextPath, []byte(prompt), 0600); err != nil {
				return SpawnResult{}, err
			}
			argv, err = s.Registry.BuildCommandWithOptions(config.CommandOptions{
				Harness:     member.Harness,
				Model:       model,
				Reasoning:   reasoning,
				Permission:  permission,
				ContextText: prompt,
				ContextFile: contextPath,
				SessionID:   workerSessionID,
			})
			if err != nil {
				return SpawnResult{}, err
			}
		} else if workerSessionID != "" {
			argv, err = s.Registry.BuildCommandWithOptions(config.CommandOptions{
				Harness:    member.Harness,
				Model:      model,
				Reasoning:  reasoning,
				Permission: permission,
				SessionID:  workerSessionID,
			})
			if err != nil {
				return SpawnResult{}, err
			}
		}
	}
	if opts.Assignment == "" {
		if lead.Manual && permission == "collaborate" {
			argv = appendHarnessAccessDirs(argv, member.Harness, permission, s.Paths)
		} else if strings.EqualFold(member.Harness, "agy") {
			argv = appendHarnessAccessDirs(argv, member.Harness, permission, s.Paths)
		}
	}
	env := map[string]string{
		"REX_ADE_ROOT": rec.Root, "REX_ADE_PROJECT": rec.Key, "REX_ADE_TEAM_FILE": teamFile, "REX_ADE_SKILL": s.Paths.SkillFile, "REX_ADE_REPOS": strings.Join(rec.Repos, ","), "REX_ADE_TASK": opts.TaskSlug,
		"REX_ADE_ROLE":      strings.TrimPrefix(alias, "@"),
		"REX_ADE_LIFECYCLE": lifecycle,
	}

	blk, err := s.Client.SplitBlock(rex.SplitRequest{
		SessionID:   opts.SessionID,
		WindowID:    opts.WindowID,
		AnchorBlock: anchorBlock,
		Direction:   direction,
		Ratio:       ratio,
		Label:       alias,
		Cwd:         cwd,
		Command:     argv,
		Env:         env,
		Focus:       false,
	})
	if err != nil {
		return SpawnResult{}, err
	}

	if blk.ID == "" || registry.Agents[blk.ID] != nil {
		return SpawnResult{}, fmt.Errorf("invalid new pane ID")
	}
	now := time.Now().UTC()
	registry.Agents[blk.ID] = &state.Agent{
		Project:        rec.Key,
		Root:           rec.Root,
		Task:           lead.Task,
		TaskID:         taskID,
		PaneToken:      workerPaneToken,
		AgentSessionID: workerSessionID,
		Model:          model,
		Reasoning:      reasoning,
		Permission:     permission,
		WorkDir:        cwd,
		Repo:           repo,
		Parent:         opts.Parent,
		Assignment:     opts.Assignment,
		Session:        opts.SessionID,
		Window:         opts.WindowID,
		Block:          blk.ID,
		Alias:          alias,
		Lifecycle:      lifecycle,
		Harness:        member.Harness,
		Phase:          "ready",
		Updated:        now,
	}
	if opts.Assignment != "" {
		registry.Agents[blk.ID].Phase = "working"
	} else {
		if task != nil {
			liveBlockIDs := map[string]bool{}
			for _, b := range blocks {
				liveBlockIDs[b.ID] = true
			}
			maxOrder := 0
			for i := range task.Panes {
				if task.Panes[i].Order > maxOrder {
					maxOrder = task.Panes[i].Order
				}
				if !task.Panes[i].Closed && task.Panes[i].BlockID != "" && !liveBlockIDs[task.Panes[i].BlockID] {
					task.Panes[i].Closed = true
				}
			}
			task.Panes = append(task.Panes, state.TaskPane{
				Order:          maxOrder + 1,
				Alias:          alias,
				Member:         name,
				Lead:           false,
				Harness:        member.Harness,
				Model:          model,
				Reasoning:      reasoning,
				Permission:     permission,
				Lifecycle:      lifecycle,
				Repo:           repo,
				WorkDir:        cwd,
				ContextFile:    contextPath,
				BlockID:        blk.ID,
				PaneToken:      workerPaneToken,
				AgentSessionID: workerSessionID,
				StartedAt:      now,
			})
			task.UpdatedAt = now
		}
	}
	if err := registry.Save(); err != nil {
		return SpawnResult{}, err
	}
	if len(workers) == 0 {
		_ = s.Client.ResizePane(opts.SessionID, "horizontal", lead.Block, blk.ID, 0.65)
	}
	if boardPresent {
		br := lead.BoardRatio
		if br <= 0 {
			br = tm.Layout.EffectiveBoardRatio()
		}
		_ = s.Client.ResizePane(opts.SessionID, "horizontal", lead.BoardBlock, lead.Block, float64(br)/100.0)
	}
	recycled := false
	if victim != nil {
		current, err := s.Client.GetBlock(victim.ID)
		if err == nil && registry.Agents[victim.ID].Matches(current) && (current.ProgramStatus == rex.StatusIdle || current.ProgramStatus == rex.StatusDone) && s.Client.CloseBlock(victim.ID) == nil {
			registry.Agents[victim.ID].Released = true
			if task := registry.Tasks[taskID]; task != nil {
				for i := range task.Panes {
					if task.Panes[i].BlockID == victim.ID {
						task.Panes[i].Closed = true
					}
				}
			}
			recycled = true
			if err := registry.Save(); err != nil {
				return SpawnResult{}, err
			}
		}
	}
	return SpawnResult{
		Block:    blk,
		Command:  argv,
		Recycled: recycled,
	}, nil
}

func appendHarnessAccessDirs(argv []string, harness, permission string, paths config.Paths) []string {
	if permission == "collaborate" {
		if paths.StateDir != "" {
			argv = append(argv, "--add-dir", paths.StateDir)
		}
		return argv
	}
	if strings.EqualFold(harness, "agy") && permission != "" && !strings.EqualFold(permission, "full") {
		if paths.ConfigDir != "" {
			argv = append(argv, "--add-dir", paths.ConfigDir)
		}
		if paths.StateDir != "" && paths.StateDir != paths.ConfigDir {
			argv = append(argv, "--add-dir", paths.StateDir)
		}
	}
	return argv
}

func ensureGitWorktree(repoRoot, slug string) (string, error) {
	wtDir := filepath.Join(repoRoot, ".worktrees", slug)
	if _, err := os.Stat(wtDir); err == nil {
		top, topErr := exec.Command("git", "-C", wtDir, "rev-parse", "--show-toplevel").Output()
		branch, branchErr := exec.Command("git", "-C", wtDir, "branch", "--show-current").Output()
		if topErr != nil || branchErr != nil || filepath.Clean(strings.TrimSpace(string(top))) != wtDir || strings.TrimSpace(string(branch)) != "ade/"+slug {
			return "", fmt.Errorf("invalid existing worktree %s", wtDir)
		}
		return wtDir, nil
	}
	if err := os.MkdirAll(filepath.Dir(wtDir), 0o755); err != nil {
		return "", err
	}
	branch := "ade/" + slug
	cmd := exec.Command("git", "-C", repoRoot, "worktree", "add", "-b", branch, wtDir)
	if out, err := cmd.CombinedOutput(); err != nil {
		cmd2 := exec.Command("git", "-C", repoRoot, "worktree", "add", wtDir, branch)
		if out2, err2 := cmd2.CombinedOutput(); err2 != nil {
			return "", fmt.Errorf("git worktree add failed: %v (%s / %s)", err2, strings.TrimSpace(string(out)), strings.TrimSpace(string(out2)))
		}
	}
	return wtDir, nil
}
