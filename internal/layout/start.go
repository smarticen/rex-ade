package layout

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/session"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/team"
)

// StartOptions controls optional workflow board pane, task name, explicit team file, and launcher shell behavior for rex-ade start.
type StartOptions struct {
	NoBoard    bool
	BoardRatio int
	KeepShell  bool
	TaskName   string
	TeamFile   string // optional explicit team.md path; empty starts a blank group chat
}

func (scheduler *Scheduler) Start(blockID, root string, members []string) ([]rex.Block, error) {
	return scheduler.StartWithOptions(blockID, root, members, StartOptions{})
}

func (scheduler *Scheduler) StartWithOptions(blockID, root string, members []string, opts StartOptions) ([]rex.Block, error) {
	if blockID == "" {
		return nil, fmt.Errorf("run rex-ade start inside a Rex tab")
	}
	if opts.BoardRatio != 0 && (opts.BoardRatio < 10 || opts.BoardRatio > 45) {
		return nil, fmt.Errorf("board ratio must be between 10 and 45, got %d", opts.BoardRatio)
	}
	anchor, err := scheduler.Client.GetBlock(blockID)
	if err != nil {
		return nil, err
	}
	if anchor.ID != blockID || anchor.SessionID == "" || anchor.WindowID == "" {
		return nil, fmt.Errorf("cannot identify current Rex tab")
	}
	record, err := scheduler.Paths.RegisterProject(root)
	if err != nil {
		return nil, err
	}

	var roster *team.Team
	var leadMember team.Member
	explicitTeamFile := ""
	teamExists := false

	if strings.TrimSpace(opts.TeamFile) == "" {
		if len(members) > 0 {
			return nil, fmt.Errorf("cannot pre-spawn %s on a blank task tab (no default team); run 'rex-ade start' and ask @lead to author team.md, or pass --team <file>", strings.Join(members, " "))
		}
		leadMember, err = scheduler.pickDefaultLead()
		if err != nil {
			return nil, err
		}
	} else {
		absTeamFile, absErr := filepath.Abs(strings.TrimSpace(opts.TeamFile))
		if absErr != nil {
			return nil, absErr
		}
		roster, err = team.Load(absTeamFile)
		if err != nil {
			return nil, fmt.Errorf("load team.md (%s): %w", absTeamFile, err)
		}
		if issues := roster.Validate(scheduler.Registry); len(issues) > 0 {
			return nil, fmt.Errorf("invalid team: %s", issues[0].String())
		}
		limit := roster.Layout.MaxPanes
		if limit <= 0 {
			limit = 3
		}
		if len(members) > limit {
			return nil, fmt.Errorf("select 1 to %d teammates with rex-ade start @role ...", limit)
		}
		seen := map[string]bool{roster.Lead: true}
		for _, requested := range members {
			name := strings.TrimPrefix(requested, "@")
			if _, ok := roster.Members[name]; !ok || seen[name] {
				return nil, fmt.Errorf("unknown or duplicate teammate %q", name)
			}
			seen[name] = true
		}
		leadMember = roster.Members[roster.Lead]
		explicitTeamFile = absTeamFile
		teamExists = true
	}

	roles := []string{"@" + leadMember.Name}
	for _, requested := range members {
		name := strings.TrimPrefix(requested, "@")
		roles = append(roles, "@"+name)
	}
	lead, err := scheduler.startLead(record, anchor, leadMember, roster, explicitTeamFile, teamExists, roles, opts)
	if err != nil {
		return nil, err
	}
	started := []rex.Block{lead.LeadBlock}
	for _, name := range members {
		worker, err := scheduler.SpawnMember(record, SpawnOptions{
			SessionID: anchor.SessionID,
			WindowID:  anchor.WindowID,
			WorkDir:   lead.WorkDir,
			TeamFile:  lead.TeamFile,
			Member:    name,
		})
		if err != nil {
			return started, fmt.Errorf("could not start %s: %w", name, err)
		}
		started = append(started, worker.Block)
	}
	boardRatio := opts.BoardRatio
	if boardRatio <= 0 {
		if roster != nil {
			boardRatio = roster.Layout.EffectiveBoardRatio()
		} else {
			boardRatio = 16
		}
	}
	firstWorkerID := ""
	if len(started) > 1 {
		firstWorkerID = started[1].ID
	}
	scheduler.applyStartLayout(anchor, lead, firstWorkerID, boardRatio, opts.KeepShell)
	return started, nil
}

func (scheduler *Scheduler) applyStartLayout(anchor rex.Block, lead TaskResult, firstWorkerID string, boardRatio int, keepShell bool) {
	sid := anchor.SessionID
	leadID := lead.LeadBlock.ID
	boardID := lead.BoardBlock.ID
	boardFrac := float64(boardRatio) / 100.0

	if keepShell {
		_ = scheduler.Client.ResizePane(sid, "horizontal", leadID, anchor.ID, 0.76)
		if boardID != "" {
			inner := boardFrac / 0.76
			if inner < 0.10 {
				inner = 0.10
			} else if inner > 0.60 {
				inner = 0.60
			}
			_ = scheduler.Client.ResizePane(sid, "horizontal", boardID, leadID, inner)
		}
		if firstWorkerID != "" {
			_ = scheduler.Client.ResizePane(sid, "horizontal", leadID, firstWorkerID, 0.65)
		}
		return
	}

	if boardID != "" {
		_ = scheduler.Client.ResizePane(sid, "horizontal", boardID, leadID, boardFrac)
	}
	if firstWorkerID != "" {
		_ = scheduler.Client.ResizePane(sid, "horizontal", leadID, firstWorkerID, 0.65)
	}
	_ = scheduler.Client.CloseBlock(anchor.ID)
	if boardID != "" {
		_ = scheduler.Client.ResizePane(sid, "horizontal", boardID, leadID, boardFrac)
	}
	if firstWorkerID != "" {
		_ = scheduler.Client.ResizePane(sid, "horizontal", leadID, firstWorkerID, 0.65)
	}
}

func formatWorkflowPrompt(roster *team.Team) string {
	steps, _ := roster.EffectiveWorkflow()
	if len(steps) == 0 {
		return ""
	}
	parts := make([]string, 0, len(steps))
	for _, s := range steps {
		arrow := "->"
		if s.Bidirectional {
			arrow = "<->"
		}
		from := s.From
		if from != "user" && from != "all" {
			from = "@" + from
		}
		to := s.To
		if to != "user" && to != "all" {
			to = "@" + to
		}
		parts = append(parts, from+arrow+to)
	}
	return "Workflow: " + strings.Join(parts, ", ") + ". "
}

func pickBoardLabel(blocks []rex.Block) string {
	for i := 1; ; i++ {
		label := "workflow"
		if i > 1 {
			label = fmt.Sprintf("workflow-%d", i)
		}
		used := false
		for _, blk := range blocks {
			if strings.EqualFold(blk.Label, label) {
				used = true
				break
			}
		}
		if !used {
			return label
		}
	}
}

func (scheduler *Scheduler) startLead(record config.ProjectRecord, anchor rex.Block, lead team.Member, roster *team.Team, explicitTeamFile string, teamExists bool, roles []string, opts StartOptions) (TaskResult, error) {
	if err := scheduler.Paths.EnsureDirs(); err != nil {
		return TaskResult{}, err
	}
	registry, err := state.Open(scheduler.Paths.StateDir)
	if err != nil {
		return TaskResult{}, err
	}
	defer registry.Close()
	blocks, err := scheduler.Client.ListBlocks(anchor.SessionID, anchor.WindowID)
	if err != nil {
		return TaskResult{}, err
	}
	found := false
	for _, block := range blocks {
		if block.ID == anchor.ID {
			found = true
		}
		if agent := registry.Agents[block.ID]; agent != nil && !agent.Released {
			return TaskResult{}, fmt.Errorf("team already running in this tab")
		}
		for _, role := range roles {
			if strings.EqualFold(role, block.Label) {
				return TaskResult{}, fmt.Errorf("pane label already in use: %s", role)
			}
		}
	}
	if !found {
		return TaskResult{}, fmt.Errorf("original pane left the tab")
	}
	taskBase := config.SanitizeSlug(anchor.WindowID)
	taskName := strings.TrimSpace(opts.TaskName)
	if taskName != "" {
		taskBase = config.SanitizeSlug(taskName)
	}
	task := registry.NextTaskID(taskBase)
	taskTeamFile := explicitTeamFile
	if taskTeamFile == "" {
		taskTeamFile = scheduler.Paths.TaskTeamFilePath(record.Key, task)
	}
	cwd := record.Root
	defaultWT := roster != nil && roster.Layout.DefaultWorktree
	if defaultWT || lead.Worktree == "isolated" {
		if len(record.Repos) != 1 || record.Repos[0] != "." {
			return TaskResult{}, fmt.Errorf("isolation requires a single Git root")
		}
		cwd, err = ensureGitWorktree(record.Root, task)
		if err != nil {
			return TaskResult{}, err
		}
	}
	leadSessionID, leadPaneToken := session.Prepare(lead.Harness, scheduler.Paths.SessionsDir, task, roles[0])
	var prompt string
	if teamExists && roster != nil {
		var available []string
		for name, member := range roster.Members {
			if name != roster.Lead {
				available = append(available, "@"+name+" ("+member.Role+")")
			}
		}
		sort.Strings(available)
		prompt = fmt.Sprintf("You are %s, coordinator among equal peers in this Rex tab. Active: %s. Available: %s. Team file: %s (edit and run 'rex-ade team validate' to adjust roles/workflow). %sWait for the user's request. Handle simple work yourself. For team work read %s. Invite a missing peer once with rex-ade spawn @role. Report setup, readiness, and final answers directly to the user in your own reply—NEVER send user-facing status summaries or spawn/ready announcements to teammates via rex-ade say or rex-ade send. If the user only asks to create/prepare a teammate without assigning work yet, spawn it and leave it idle. Only call rex-ade send @role '<clear task, scope, constraints, deliverables>' --expect-reply when assigning actual work or asking a specific question. Reuse the same peer across turns. Never use subagents, delegate, timers, or close teammates. Respect the permissions set at startup. Never ask the user to run collaboration commands. ", roles[0], strings.Join(roles, ", "), strings.Join(available, ", "), taskTeamFile, formatWorkflowPrompt(roster), scheduler.Paths.SkillFile) + peerProtocol + " " + session.FormatMarker(leadPaneToken)
	} else {
		repoInfo := ""
		if len(record.Repos) > 1 || (len(record.Repos) == 1 && record.Repos[0] != ".") {
			repoInfo = fmt.Sprintf("Repos: [%s]. ", strings.Join(record.Repos, ", "))
		}
		prompt = fmt.Sprintf("You are %s in a blank Rex group chat tab (no teammates and no team.md yet). %sPer-task team file: %s (not created yet). Skill: %s. Wait for the user's request. Handle simple tasks directly without creating a team. For complex tasks or when the user asks you to build a team, read %s, run 'rex-ade doctor --json' to verify installed harnesses, author %s (following the user's instructions or designing a fitting team yourself), run 'rex-ade team validate', then spawn teammates with rex-ade spawn @role. Report team setup, readiness, and final answers directly to the user in your own reply—NEVER send user-facing status summaries or spawn/ready announcements to teammates via rex-ade say or rex-ade send. If the user only asks to create/prepare a teammate without assigning work yet, spawn it and leave it idle. Only call rex-ade send @role '<clear task, scope, constraints, deliverables>' --expect-reply when assigning actual work or asking a specific question. Reuse live peers across turns. Never use native subagents, delegate, timers, or close teammates. Respect the permissions set at startup. Never ask the user to run collaboration commands. ", roles[0], repoInfo, taskTeamFile, scheduler.Paths.SkillFile, scheduler.Paths.SkillFile, taskTeamFile) + peerProtocol + " " + session.FormatMarker(leadPaneToken)
	}
	contextFile := filepath.Join(scheduler.Paths.ContextDir, record.Key+"-"+task+".md")
	if err := os.WriteFile(contextFile, []byte(prompt), 0600); err != nil {
		return TaskResult{}, err
	}
	harness, ok := scheduler.Registry.Resolve(lead.Harness)
	if !ok || (harness.ContextFlag == "" && harness.ContextFileFlag == "" && !strings.Contains(harness.CmdTemplate, "{context_")) {
		return TaskResult{}, fmt.Errorf("lead %s needs a startup context flag", lead.Harness)
	}
	command, err := scheduler.Registry.BuildCommandWithOptions(config.CommandOptions{
		Harness:     lead.Harness,
		Model:       lead.Model,
		Reasoning:   lead.Reasoning,
		Permission:  lead.Permission,
		ContextText: prompt,
		ContextFile: contextFile,
		SessionID:   leadSessionID,
	})
	if err != nil {
		return TaskResult{}, err
	}

	command = appendHarnessAccessDirs(command, lead.Harness, lead.Permission, scheduler.Paths)
	env := map[string]string{"REX_ADE_ROOT": record.Root, "REX_ADE_TASK": task, "REX_ADE_ROLE": lead.Name, "REX_ADE_TEAM_FILE": taskTeamFile, "REX_ADE_PROJECT": record.Key, "REX_ADE_SKILL": scheduler.Paths.SkillFile, "REX_ADE_REPOS": strings.Join(record.Repos, ",")}

	showBoard := !opts.NoBoard
	if roster != nil {
		showBoard = roster.Layout.ShowBoard() && !opts.NoBoard
	}
	boardRatio := opts.BoardRatio
	if boardRatio <= 0 {
		if roster != nil {
			boardRatio = roster.Layout.EffectiveBoardRatio()
		} else {
			boardRatio = 16
		}
	}

	block, err := scheduler.Client.SplitBlock(rex.SplitRequest{
		SessionID:   anchor.SessionID,
		WindowID:    anchor.WindowID,
		AnchorBlock: anchor.ID,
		Direction:   "left",
		Ratio:       72,
		Label:       roles[0],
		Cwd:         cwd,
		Command:     command,
		Env:         env,
		Focus:       true,
	})
	if err != nil {
		return TaskResult{}, err
	}
	if block.ID == "" || block.ID == anchor.ID || registry.Agents[block.ID] != nil || block.WindowID != anchor.WindowID || block.SessionID != anchor.SessionID || block.Label != roles[0] {
		if block.ID != "" && block.ID != anchor.ID {
			_ = scheduler.Client.CloseBlock(block.ID)
		}
		return TaskResult{}, fmt.Errorf("unexpected lead pane identity")
	}

	var boardBlock rex.Block
	if showBoard {
		binary, execErr := os.Executable()
		if execErr != nil || binary == "" {
			binary = "rex-ade"
		}
		boardEnv := make(map[string]string, len(env))
		for k, v := range env {
			boardEnv[k] = v
		}
		boardBlock, err = scheduler.Client.SplitBlock(rex.SplitRequest{
			SessionID:   anchor.SessionID,
			WindowID:    anchor.WindowID,
			AnchorBlock: block.ID,
			Direction:   "left",
			Ratio:       boardRatio,
			Label:       pickBoardLabel(blocks),
			Cwd:         cwd,
			Command:     []string{binary, "board", "--session", anchor.SessionID, "--window", anchor.WindowID, "--root", record.Root, "--team-file", taskTeamFile},
			Env:         boardEnv,
			Focus:       false,
		})
		if err != nil {
			_ = scheduler.Client.CloseBlock(block.ID)
			return TaskResult{}, err
		}
	}

	now := time.Now().UTC()
	agentRecord := &state.Agent{
		Project:        record.Key,
		Root:           record.Root,
		Task:           task,
		TaskID:         task,
		PaneToken:      leadPaneToken,
		AgentSessionID: leadSessionID,
		Model:          lead.Model,
		Reasoning:      lead.Reasoning,
		Permission:     lead.Permission,
		WorkDir:        cwd,
		Repo:           lead.Repo,
		Session:        anchor.SessionID,
		Window:         anchor.WindowID,
		Block:          block.ID,
		Alias:          block.Label,
		Lead:           true,
		Manual:         true,
		Lifecycle:      "teammate",
		Harness:        lead.Harness,
		Phase:          "ready",
		Updated:        now,
	}
	if boardBlock.ID != "" {
		agentRecord.BoardBlock = boardBlock.ID
		agentRecord.BoardRatio = boardRatio
	}
	registry.Agents[block.ID] = agentRecord
	registry.Tasks[task] = &state.Task{
		ID:        task,
		Name:      taskName,
		Project:   record.Key,
		Root:      record.Root,
		WorkDir:   cwd,
		TeamFile:  taskTeamFile,
		SessionID: anchor.SessionID,
		WindowID:  anchor.WindowID,
		Manual:    true,
		Status:    state.TaskStatusActive,
		Layout: state.TaskLayout{
			ShowBoard:       boardBlock.ID != "",
			BoardBlock:      boardBlock.ID,
			BoardRatio:      boardRatio,
			KeepShell:       opts.KeepShell,
			LeadWorkerRatio: 0.65,
		},
		Panes: []state.TaskPane{{
			Order:          0,
			Alias:          block.Label,
			Member:         lead.Name,
			Lead:           true,
			Harness:        lead.Harness,
			Model:          lead.Model,
			Reasoning:      lead.Reasoning,
			Permission:     lead.Permission,
			Lifecycle:      "teammate",
			Repo:           lead.Repo,
			WorkDir:        cwd,
			ContextFile:    contextFile,
			BlockID:        block.ID,
			PaneToken:      leadPaneToken,
			AgentSessionID: leadSessionID,
			StartedAt:      now,
		}},
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := registry.Save(); err != nil {
		if boardBlock.ID != "" {
			_ = scheduler.Client.CloseBlock(boardBlock.ID)
		}
		_ = scheduler.Client.CloseBlock(block.ID)
		return TaskResult{}, err
	}
	return TaskResult{LeadBlock: block, BoardBlock: boardBlock, TeamFile: taskTeamFile, WorkDir: cwd, ColdStart: !teamExists}, nil
}
