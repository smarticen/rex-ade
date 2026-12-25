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

func (scheduler *Scheduler) currentTeam(record config.ProjectRecord) (*team.Team, error) {
	if _, err := os.Stat(record.TeamFile); !os.IsNotExist(err) {
		return team.Load(record.TeamFile)
	}
	defaults, err := team.DefaultTeam(scheduler.Registry)
	if err != nil {
		return nil, err
	}
	for name, member := range defaults.Members {
		member.Harness = defaults.Members[defaults.Lead].Harness
		member.Model = "default"
		member.Permission = "full"
		defaults.Members[name] = member
	}
	return defaults, nil
}

// StartOptions controls optional workflow board pane, task name, and launcher shell behavior for rex-ade start.
type StartOptions struct {
	NoBoard    bool
	BoardRatio int
	KeepShell  bool
	TaskName   string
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
	roster, err := scheduler.currentTeam(record)
	if err != nil {
		return nil, err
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
	roles := []string{"@" + roster.Lead}
	seen := map[string]bool{roster.Lead: true}
	for _, requested := range members {
		name := strings.TrimPrefix(requested, "@")
		if _, ok := roster.Members[name]; !ok || seen[name] {
			return nil, fmt.Errorf("unknown or duplicate teammate %q", name)
		}
		seen[name] = true
		roles = append(roles, "@"+name)
	}
	lead, err := scheduler.startLead(record, anchor, roster, roles, opts)
	if err != nil {
		return nil, err
	}
	started := []rex.Block{lead.LeadBlock}
	for _, name := range members {
		worker, err := scheduler.SpawnMember(record, SpawnOptions{SessionID: anchor.SessionID, WindowID: anchor.WindowID, WorkDir: lead.WorkDir, Member: name})
		if err != nil {
			return started, fmt.Errorf("could not start %s: %w", name, err)
		}
		started = append(started, worker.Block)
	}
	boardRatio := opts.BoardRatio
	if boardRatio <= 0 {
		boardRatio = roster.Layout.EffectiveBoardRatio()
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

func (scheduler *Scheduler) startLead(record config.ProjectRecord, anchor rex.Block, roster *team.Team, roles []string, opts StartOptions) (TaskResult, error) {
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
	lead := roster.Members[roster.Lead]
	taskBase := config.SanitizeSlug(anchor.WindowID)
	taskName := strings.TrimSpace(opts.TaskName)
	if taskName != "" {
		taskBase = config.SanitizeSlug(taskName)
	}
	task := registry.NextTaskID(taskBase)
	cwd := record.Root
	if roster.Layout.DefaultWorktree || lead.Worktree == "isolated" {
		if len(record.Repos) != 1 || record.Repos[0] != "." {
			return TaskResult{}, fmt.Errorf("isolation requires a single Git root")
		}
		cwd, err = ensureGitWorktree(record.Root, task)
		if err != nil {
			return TaskResult{}, err
		}
	}
	leadSessionID, leadPaneToken := session.Prepare(lead.Harness, scheduler.Paths.SessionsDir, task, roles[0])
	var available []string
	for name, member := range roster.Members {
		if name != roster.Lead {
			available = append(available, "@"+name+" ("+member.Role+")")
		}
	}
	sort.Strings(available)
	prompt := fmt.Sprintf("You are %s, coordinator among equal peers in this Rex tab. Active: %s. Available: %s. %sWait for the user's request. Handle simple work yourself. For team work read %s. Invite a missing peer once with rex-ade spawn @role, then use rex-ade send @role 'message' or rex-ade say 'group update'. Reuse the same peer across turns. Coordinate independent work in parallel, share progress proactively, answer questions and verify the combined results. Never use subagents, delegate, timers, or close teammates. Respect the permissions set at startup. Never ask the user to run collaboration commands. ", roles[0], strings.Join(roles, ", "), strings.Join(available, ", "), formatWorkflowPrompt(roster), scheduler.Paths.SkillFile) + peerProtocol + " " + session.FormatMarker(leadPaneToken)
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

	if lead.Permission == "collaborate" {
		command = append(command, "--add-dir", scheduler.Paths.StateDir)
	}
	env := map[string]string{"REX_ADE_ROOT": record.Root, "REX_ADE_TASK": task, "REX_ADE_ROLE": lead.Name, "REX_ADE_TEAM_FILE": record.TeamFile, "REX_ADE_PROJECT": record.Key, "REX_ADE_SKILL": scheduler.Paths.SkillFile, "REX_ADE_REPOS": strings.Join(record.Repos, ",")}

	showBoard := roster.Layout.ShowBoard() && !opts.NoBoard
	boardRatio := opts.BoardRatio
	if boardRatio <= 0 {
		boardRatio = roster.Layout.EffectiveBoardRatio()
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
			Command:     []string{binary, "board", "--session", anchor.SessionID, "--window", anchor.WindowID, "--root", record.Root},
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
		TeamFile:  record.TeamFile,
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
	return TaskResult{LeadBlock: block, BoardBlock: boardBlock, WorkDir: cwd}, nil
}
