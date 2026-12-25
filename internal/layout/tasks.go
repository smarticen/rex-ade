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

// ResumeOptions controls how a closed (or active) task is resumed.
type ResumeOptions struct {
	TaskQuery    string
	CurrentBlock string // os.Getenv("REX_BLOCK")
	Here         bool   // force in-place restore inside CurrentBlock's tab
	NewTab       bool   // force opening a new tab in the project's Rex session
	Fresh        bool   // restore layout without resuming agent chat sessions
	AllPanes     bool   // also restore panes that were closed individually before tab close
	NoBoard      bool   // override layout to skip opening workflow board pane
	KeepShell    bool   // keep original launcher shell when restoring in-place
	SessionOpts  session.DiscoverOptions
}

// ResumePaneResult reports how each pane was restored.
type ResumePaneResult struct {
	Alias          string   `json:"alias"`
	Harness        string   `json:"harness"`
	BlockID        string   `json:"block_id"`
	AgentSessionID string   `json:"agent_session_id,omitempty"`
	ResumedChat    bool     `json:"resumed_chat"`
	FallbackReason string   `json:"fallback_reason,omitempty"`
	Command        []string `json:"-"`
}

// ResumeResult summarizes the outcome of ResumeTask.
type ResumeResult struct {
	Task          *state.Task        `json:"task"`
	AlreadyActive bool               `json:"already_active,omitempty"`
	InPlace       bool               `json:"in_place,omitempty"`
	SessionID     string             `json:"session_id,omitempty"`
	WindowID      string             `json:"window_id,omitempty"`
	BoardBlockID  string             `json:"board_block_id,omitempty"`
	Panes         []ResumePaneResult `json:"panes,omitempty"`
}

// ReconcileTasks synchronizes registry.Tasks with live Rex sessions/blocks and discovers
// persisted native session IDs (e.g., Codex rollout files, OpenCode sessions).
// It returns tasks sorted newest-first by UpdatedAt and whether Rex was reachable.
func (s *Scheduler) ReconcileTasks(sessionOpts session.DiscoverOptions) ([]*state.Task, bool, error) {
	registry, err := state.Open(s.Paths.StateDir)
	if err != nil {
		return nil, false, err
	}
	changed := synthesizeLegacyTasks(registry)

	type activeCheck struct {
		taskID    string
		sessionID string
		windowID  string
	}
	var checks []activeCheck
	for _, t := range registry.Tasks {
		if t != nil && t.Status == state.TaskStatusActive {
			checks = append(checks, activeCheck{taskID: t.ID, sessionID: t.SessionID, windowID: t.WindowID})
		}
	}

	type discoverTarget struct {
		taskID    string
		paneIndex int
		harness   string
		paneToken string
		workDir   string
		startedAt time.Time
	}
	var discoverTargets []discoverTarget
	excludeIDs := map[string]bool{}
	for _, t := range registry.Tasks {
		if t == nil {
			continue
		}
		for i, p := range t.Panes {
			if p.AgentSessionID != "" {
				excludeIDs[p.AgentSessionID] = true
				continue
			}
			if p.PaneToken != "" || p.Harness == "opencode" {
				discoverTargets = append(discoverTargets, discoverTarget{
					taskID:    t.ID,
					paneIndex: i,
					harness:   p.Harness,
					paneToken: p.PaneToken,
					workDir:   firstNonEmptyStr(p.WorkDir, t.WorkDir, t.Root),
					startedAt: p.StartedAt,
				})
			}
		}
	}
	if changed {
		_ = registry.Save()
	}
	registry.Close()

	// Probe Rex outside the registry lock.
	rexAvailable := false
	liveSessions := map[string]bool{}
	liveWindowsBySession := map[string]map[string]bool{}
	windowErrBySession := map[string]bool{}
	liveBlocksByTask := map[string]map[string]bool{}
	checkErrByTask := map[string]bool{}

	if s.Client != nil {
		if sessions, err := s.Client.ListSessions(); err == nil {
			rexAvailable = true
			for _, ses := range sessions {
				liveSessions[ses.ID] = true
			}
			for _, chk := range checks {
				if !liveSessions[chk.sessionID] {
					liveBlocksByTask[chk.taskID] = nil
					continue
				}
				wset, checked := liveWindowsBySession[chk.sessionID]
				if !checked && !windowErrBySession[chk.sessionID] {
					if wins, winErr := s.Client.ListWindows(chk.sessionID); winErr == nil {
						wset = map[string]bool{}
						for _, w := range wins {
							wset[w.ID] = true
						}
						liveWindowsBySession[chk.sessionID] = wset
					} else {
						windowErrBySession[chk.sessionID] = true
					}
				}
				if wset != nil && !wset[chk.windowID] {
					// Window was closed while its session remained open.
					liveBlocksByTask[chk.taskID] = nil
					continue
				}
				blocks, err := s.Client.ListBlocks(chk.sessionID, chk.windowID)
				if err != nil {
					checkErrByTask[chk.taskID] = true
					continue
				}
				set := map[string]bool{}
				for _, b := range blocks {
					set[b.ID] = true
				}
				liveBlocksByTask[chk.taskID] = set
			}
		}
	}

	// Discover native session IDs outside the lock.
	type discoveredSession struct {
		taskID    string
		paneIndex int
		sessionID string
	}
	var discovered []discoveredSession
	for _, dt := range discoverTargets {
		if id, ok := session.Discover(dt.harness, dt.paneToken, dt.workDir, dt.startedAt, excludeIDs, sessionOpts); ok && id != "" {
			excludeIDs[id] = true
			discovered = append(discovered, discoveredSession{
				taskID:    dt.taskID,
				paneIndex: dt.paneIndex,
				sessionID: id,
			})
		}
	}

	// Re-acquire lock to apply reconciled changes atomically.
	registry, err = state.Open(s.Paths.StateDir)
	if err != nil {
		return nil, rexAvailable, err
	}
	defer registry.Close()

	now := time.Now().UTC()
	dirty := false

	for _, ds := range discovered {
		t := registry.Tasks[ds.taskID]
		if t == nil || ds.paneIndex < 0 || ds.paneIndex >= len(t.Panes) {
			continue
		}
		p := &t.Panes[ds.paneIndex]
		if p.AgentSessionID == "" {
			p.AgentSessionID = ds.sessionID
			if a := registry.Agents[p.BlockID]; a != nil {
				a.AgentSessionID = ds.sessionID
			}
			dirty = true
		}
	}

	if rexAvailable {
		for _, chk := range checks {
			if checkErrByTask[chk.taskID] {
				continue
			}
			t := registry.Tasks[chk.taskID]
			if t == nil || t.Status != state.TaskStatusActive {
				continue
			}
			liveSet := liveBlocksByTask[chk.taskID]
			// Count live managed (non-delegate) panes belonging to this task.
			liveManaged := 0
			if len(liveSet) > 0 {
				for _, p := range t.Panes {
					if p.BlockID != "" && liveSet[p.BlockID] {
						liveManaged++
					}
				}
			}
			if liveManaged == 0 {
				// Entire tab (or all its managed panes) is gone: transition to closed
				// while PRESERVING !pane.Closed for panes that were alive at close time.
				t.Status = state.TaskStatusClosed
				t.ClosedAt = now
				t.UpdatedAt = now
				for _, a := range registry.Agents {
					if taskMatchesAgent(t, a) && !a.Released {
						a.Released = true
					}
				}
				dirty = true
				continue
			}
			// Window is still alive: any individually missing pane was closed before tab close.
			for i := range t.Panes {
				p := &t.Panes[i]
				if !p.Closed && p.BlockID != "" && !liveSet[p.BlockID] {
					p.Closed = true
					if a := registry.Agents[p.BlockID]; a != nil {
						a.Released = true
					}
					t.UpdatedAt = now
					dirty = true
				}
			}
			if t.Layout.ShowBoard && t.Layout.BoardBlock != "" && !liveSet[t.Layout.BoardBlock] {
				t.Layout.ShowBoard = false
				t.UpdatedAt = now
				dirty = true
			}
		}
	}

	if dirty {
		if err := registry.Save(); err != nil {
			return nil, rexAvailable, err
		}
	}

	tasks := make([]*state.Task, 0, len(registry.Tasks))
	for _, t := range registry.Tasks {
		if t == nil {
			continue
		}
		cp := cloneTask(t)
		tasks = append(tasks, cp)
	}
	sort.Slice(tasks, func(i, j int) bool {
		if !tasks[i].UpdatedAt.Equal(tasks[j].UpdatedAt) {
			return tasks[i].UpdatedAt.After(tasks[j].UpdatedAt)
		}
		return tasks[i].ID < tasks[j].ID
	})
	return tasks, rexAvailable, nil
}

func taskMatchesAgent(t *state.Task, a *state.Agent) bool {
	if t == nil || a == nil {
		return false
	}
	if a.TaskID != "" && a.TaskID == t.ID {
		return true
	}
	return a.Session == t.SessionID && a.Window == t.WindowID && a.Root == t.Root
}

func synthesizeLegacyTasks(registry *state.Registry) bool {
	changed := false
	for _, a := range registry.Agents {
		if a == nil || !a.Lead || a.Task == "" || a.TaskID != "" {
			continue
		}
		taskID := a.Task
		if _, exists := registry.Tasks[taskID]; exists {
			continue
		}
		status := state.TaskStatusActive
		if a.Released {
			status = state.TaskStatusClosed
		}
		workDir := firstNonEmptyStr(a.WorkDir, a.Root)
		t := &state.Task{
			ID:        taskID,
			Name:      a.Task,
			Project:   a.Project,
			Root:      a.Root,
			WorkDir:   workDir,
			SessionID: a.Session,
			WindowID:  a.Window,
			Manual:    a.Manual,
			Status:    status,
			Layout: state.TaskLayout{
				ShowBoard:       a.BoardBlock != "",
				BoardBlock:      a.BoardBlock,
				BoardRatio:      a.BoardRatio,
				LeadWorkerRatio: 0.65,
			},
			CreatedAt: a.Updated,
			UpdatedAt: a.Updated,
		}
		if a.Released {
			t.ClosedAt = a.Updated
		}
		// Collect lead + non-delegate workers on the same window.
		var peers []*state.Agent
		for _, peer := range registry.Agents {
			if peer == nil || peer.Parent != "" || peer.Assignment != "" {
				continue
			}
			if peer.Session == a.Session && peer.Window == a.Window && peer.Root == a.Root {
				peers = append(peers, peer)
			}
		}
		sort.SliceStable(peers, func(i, j int) bool {
			if peers[i].Lead != peers[j].Lead {
				return peers[i].Lead
			}
			return peers[i].Updated.Before(peers[j].Updated)
		})
		for idx, peer := range peers {
			t.Panes = append(t.Panes, state.TaskPane{
				Order:          idx,
				Alias:          peer.Alias,
				Member:         strings.TrimPrefix(peer.Alias, "@"),
				Lead:           peer.Lead,
				Harness:        peer.Harness,
				Model:          peer.Model,
				Reasoning:      peer.Reasoning,
				Permission:     peer.Permission,
				Lifecycle:      peer.Lifecycle,
				Repo:           peer.Repo,
				WorkDir:        firstNonEmptyStr(peer.WorkDir, workDir),
				BlockID:        peer.Block,
				PaneToken:      peer.PaneToken,
				AgentSessionID: peer.AgentSessionID,
				StartedAt:      peer.Updated,
				Closed:         !a.Released && peer.Released,
			})
		}
		registry.Tasks[taskID] = t
		changed = true
	}
	return changed
}

func cloneTask(t *state.Task) *state.Task {
	if t == nil {
		return nil
	}
	cp := *t
	if len(t.Panes) > 0 {
		cp.Panes = make([]state.TaskPane, len(t.Panes))
		copy(cp.Panes, t.Panes)
	}
	return &cp
}

// ResumeTask restores a closed (or archived) task's layout and reattaches each pane
// to its persisted native agent conversation ID when available.
// If the task is already active, focuses its tab instead of duplicating panes.
func (s *Scheduler) ResumeTask(opts ResumeOptions) (ResumeResult, error) {
	if opts.Here && opts.NewTab {
		return ResumeResult{}, fmt.Errorf("cannot use --here and --new-tab together")
	}
	if _, _, err := s.ReconcileTasks(opts.SessionOpts); err != nil {
		return ResumeResult{}, err
	}

	registry, err := state.Open(s.Paths.StateDir)
	if err != nil {
		return ResumeResult{}, err
	}
	taskPtr, err := registry.FindTask(opts.TaskQuery)
	if err != nil {
		registry.Close()
		return ResumeResult{}, err
	}
	task := cloneTask(taskPtr)
	excludeIDs := map[string]bool{}
	for _, t := range registry.Tasks {
		if t == nil || t.ID == task.ID {
			continue
		}
		for _, p := range t.Panes {
			if p.AgentSessionID != "" {
				excludeIDs[p.AgentSessionID] = true
			}
		}
	}
	// Check if current tab (when running inside Rex) already hosts a live managed team.
	var anchorBlock rex.Block
	anchorBusy := false
	hasAnchor := false
	if opts.CurrentBlock != "" {
		if blk, err := s.Client.GetBlock(opts.CurrentBlock); err == nil && blk.SessionID != "" && blk.WindowID != "" {
			anchorBlock = blk
			hasAnchor = true
			if blocks, err := s.Client.ListBlocks(blk.SessionID, blk.WindowID); err == nil {
				for _, b := range blocks {
					if a := registry.Agents[b.ID]; a != nil && !a.Released {
						anchorBusy = true
						break
					}
				}
			}
		}
	}
	registry.Close()

	// If already running, focus its tab instead of launching duplicates.
	if task.Status == state.TaskStatusActive {
		_ = s.Client.FocusWindow(task.SessionID, task.WindowID)
		return ResumeResult{
			Task:          task,
			AlreadyActive: true,
			SessionID:     task.SessionID,
			WindowID:      task.WindowID,
		}, nil
	}

	if opts.Here && !hasAnchor {
		return ResumeResult{}, fmt.Errorf("--here requires running inside an active Rex tab")
	}
	if opts.Here && anchorBusy {
		return ResumeResult{}, fmt.Errorf("cannot restore in-place: this tab already has a running team (use --new-tab)")
	}
	inPlace := false
	if opts.Here {
		inPlace = true
	} else if !opts.NewTab && hasAnchor && !anchorBusy {
		inPlace = true
	}

	panes := task.ResumablePanes(opts.AllPanes)
	if len(panes) == 0 {
		return ResumeResult{}, fmt.Errorf("task %q has no panes to restore", task.DisplayName())
	}

	rec, err := s.Paths.RegisterProject(task.Root)
	if err != nil {
		if _, statErr := os.Stat(task.Root); statErr != nil {
			return ResumeResult{}, fmt.Errorf("project directory %q is unavailable: %w", task.Root, statErr)
		}
		return ResumeResult{}, err
	}

	resolvedTeam, _ := team.Resolve(team.ResolveOptions{
		Paths:        s.Paths,
		ProjectKey:   rec.Key,
		TaskID:       task.ID,
		TaskTeamFile: task.TeamFile,
	})
	projectTeamFile := firstNonEmptyStr(resolvedTeam.ProjectPath, s.Paths.ProjectTeamFilePath(rec.Key))
	sessionTeamFile := firstNonEmptyStr(resolvedTeam.SessionPath, task.TeamFile, s.Paths.TaskTeamFilePath(rec.Key, task.ID))
	effectiveTeamFile := firstNonEmptyStr(resolvedTeam.Path, projectTeamFile)
	effectiveScope := resolvedTeam.EnvScope()
	pinBoardTeamFile := ""
	defaultSessionFile := s.Paths.TaskTeamFilePath(rec.Key, task.ID)
	if task.TeamFile != "" &&
		filepath.Clean(task.TeamFile) != filepath.Clean(defaultSessionFile) &&
		filepath.Clean(task.TeamFile) != filepath.Clean(projectTeamFile) {
		pinBoardTeamFile = task.TeamFile
	}

	// Build commands for all panes before mutating Rex layout.
	type plannedPane struct {
		pane           state.TaskPane
		workDir        string
		command        []string
		env            map[string]string
		agentSessionID string
		paneToken      string
		contextFile    string
		resumedChat    bool
		fallbackReason string
	}
	planned := make([]plannedPane, 0, len(panes))
	for _, p := range panes {
		workDir := firstNonEmptyStr(p.WorkDir, task.WorkDir, task.Root)
		if _, statErr := os.Stat(workDir); statErr != nil {
			workDir = task.Root
		}
		role := strings.TrimPrefix(p.Alias, "@")
		if role == "" {
			role = p.Member
		}
		lifecycle := p.Lifecycle
		if lifecycle == "" {
			lifecycle = "teammate"
		}
		env := map[string]string{
			"REX_ADE_ROOT":              rec.Root,
			"REX_ADE_PROJECT":           rec.Key,
			"REX_ADE_TEAM_FILE":         effectiveTeamFile,
			"REX_ADE_PROJECT_TEAM_FILE": projectTeamFile,
			"REX_ADE_TASK_TEAM_FILE":    sessionTeamFile,
			"REX_ADE_TEAM_SCOPE":        effectiveScope,
			"REX_ADE_SKILL":             s.Paths.SkillFile,
			"REX_ADE_REPOS":             strings.Join(rec.Repos, ","),
			"REX_ADE_TASK":              task.ID,
			"REX_ADE_ROLE":              role,
			"REX_ADE_LIFECYCLE":         lifecycle,
		}

		pp := plannedPane{
			pane:        p,
			workDir:     workDir,
			env:         env,
			paneToken:   p.PaneToken,
			contextFile: p.ContextFile,
		}

		resumed := false
		if !opts.Fresh {
			sid, ok, reason := session.ResolveForResume(p.Harness, p.AgentSessionID, p.PaneToken, workDir, p.StartedAt, excludeIDs, opts.SessionOpts)
			if ok {
				cmd, err := s.Registry.BuildCommandWithOptions(config.CommandOptions{
					Harness:    p.Harness,
					Model:      p.Model,
					Reasoning:  p.Reasoning,
					Permission: p.Permission,
					SessionID:  sid,
					Resume:     true,
				})
				if err == nil {
					cmd = appendHarnessAccessDirs(cmd, p.Harness, p.Permission, s.Paths)
					pp.command = cmd
					pp.agentSessionID = sid
					pp.resumedChat = true
					excludeIDs[sid] = true
					resumed = true
				} else {
					pp.fallbackReason = err.Error()
				}
			} else {
				pp.fallbackReason = reason
			}
		}

		if !resumed {
			newSID, newTok := session.Prepare(p.Harness, s.Paths.SessionsDir, task.ID, p.Alias)
			pp.agentSessionID = newSID
			pp.paneToken = newTok
			if newSID != "" {
				excludeIDs[newSID] = true
			}
			ctxText := ""
			ctxFile := ""
			if p.ContextFile != "" {
				if raw, readErr := os.ReadFile(p.ContextFile); readErr == nil && len(raw) > 0 {
					ctxText = replacePaneMarker(string(raw), newTok)
					ctxFile = filepath.Join(s.Paths.ContextDir, fmt.Sprintf("%s-%s-%s.md", rec.Key, task.ID, config.SanitizeSlug(p.Alias)))
					if writeErr := os.WriteFile(ctxFile, []byte(ctxText), 0o600); writeErr == nil {
						pp.contextFile = ctxFile
					}
				}
			}
			if ctxText == "" {
				ctxText = fmt.Sprintf("You are %s inside rex-ade task %s. %s", p.Alias, task.DisplayName(), session.FormatMarker(newTok))
				ctxFile = filepath.Join(s.Paths.ContextDir, fmt.Sprintf("%s-%s-%s.md", rec.Key, task.ID, config.SanitizeSlug(p.Alias)))
				if writeErr := os.WriteFile(ctxFile, []byte(ctxText), 0o600); writeErr == nil {
					pp.contextFile = ctxFile
				}
			}
			cmd, err := s.Registry.BuildCommandWithOptions(config.CommandOptions{
				Harness:     p.Harness,
				Model:       p.Model,
				Reasoning:   p.Reasoning,
				Permission:  p.Permission,
				ContextText: ctxText,
				ContextFile: ctxFile,
				SessionID:   newSID,
			})
			if err != nil {
				return ResumeResult{}, fmt.Errorf("build launch command for %s (%s): %w", p.Alias, p.Harness, err)
			}
			cmd = appendHarnessAccessDirs(cmd, p.Harness, p.Permission, s.Paths)
			pp.command = cmd
		}
		planned = append(planned, pp)
	}

	leadPlan := planned[0]
	showBoard := task.Layout.ShowBoard && !opts.NoBoard
	boardRatio := task.Layout.BoardRatio
	if boardRatio <= 0 {
		boardRatio = 16
	}
	leadWorkerRatio := task.Layout.LeadWorkerRatio
	if leadWorkerRatio <= 0 || leadWorkerRatio >= 1 {
		leadWorkerRatio = 0.65
	}
	keepShell := inPlace && opts.KeepShell

	var targetSessionID, targetWindowID string
	var leadBlock, boardBlock rex.Block
	var workerBlocks []rex.Block

	if inPlace {
		targetSessionID = anchorBlock.SessionID
		targetWindowID = anchorBlock.WindowID
		existingBlocks, _ := s.Client.ListBlocks(targetSessionID, targetWindowID)

		leadBlock, err = s.Client.SplitBlock(rex.SplitRequest{
			SessionID:   targetSessionID,
			WindowID:    targetWindowID,
			AnchorBlock: anchorBlock.ID,
			Direction:   "left",
			Ratio:       72,
			Label:       leadPlan.pane.Alias,
			Cwd:         leadPlan.workDir,
			Command:     leadPlan.command,
			Env:         leadPlan.env,
			Focus:       true,
		})
		if err != nil {
			return ResumeResult{}, err
		}
		if showBoard {
			boardBlock, err = s.spawnBoardBlock(targetSessionID, targetWindowID, leadBlock.ID, boardRatio, pickBoardLabel(existingBlocks), leadPlan.workDir, leadPlan.env, rec.Root, pinBoardTeamFile)
			if err != nil {
				_ = s.Client.CloseBlock(leadBlock.ID)
				return ResumeResult{}, err
			}
		}
	} else {
		targetSessionID = ""
		if sessions, listErr := s.Client.ListSessions(); listErr == nil {
			for _, ses := range sessions {
				if ses.ID == task.SessionID && ses.ID != "" {
					targetSessionID = ses.ID
					break
				}
			}
		}
		if targetSessionID == "" {
			openRes, openErr := s.OpenProject(task.Root)
			if openErr != nil {
				return ResumeResult{}, openErr
			}
			targetSessionID = openRes.Session.ID
		}
		win, blk, createErr := s.Client.CreateWindow(targetSessionID, "task:"+task.DisplayName(), leadPlan.workDir, leadPlan.command, leadPlan.env)
		if createErr != nil {
			return ResumeResult{}, createErr
		}
		targetWindowID = win.ID
		leadBlock = blk
		leadBlock.Label = leadPlan.pane.Alias
		_ = s.Client.SetBlockLabel(leadBlock.ID, leadPlan.pane.Alias)

		if showBoard {
			boardBlock, err = s.spawnBoardBlock(targetSessionID, targetWindowID, leadBlock.ID, boardRatio, "workflow", leadPlan.workDir, leadPlan.env, rec.Root, pinBoardTeamFile)
			if err != nil {
				_ = s.Client.CloseWindow(targetWindowID)
				return ResumeResult{}, err
			}
		}
	}

	// Restore worker panes in their original order on the right column.
	for i := 1; i < len(planned); i++ {
		wp := planned[i]
		direction := "right"
		anchorID := leadBlock.ID
		ratio := 35
		if i > 1 {
			direction = "down"
			anchorID = workerBlocks[len(workerBlocks)-1].ID
			ratio = 0
		}
		blk, splitErr := s.Client.SplitBlock(rex.SplitRequest{
			SessionID:   targetSessionID,
			WindowID:    targetWindowID,
			AnchorBlock: anchorID,
			Direction:   direction,
			Ratio:       ratio,
			Label:       wp.pane.Alias,
			Cwd:         wp.workDir,
			Command:     wp.command,
			Env:         wp.env,
			Focus:       false,
		})
		if splitErr != nil {
			return ResumeResult{}, fmt.Errorf("failed to restore pane %s: %w", wp.pane.Alias, splitErr)
		}
		workerBlocks = append(workerBlocks, blk)
	}

	firstWorkerID := ""
	if len(workerBlocks) > 0 {
		firstWorkerID = workerBlocks[0].ID
	}
	if inPlace {
		s.applyStartLayout(anchorBlock, TaskResult{LeadBlock: leadBlock, BoardBlock: boardBlock, WorkDir: leadPlan.workDir}, firstWorkerID, boardRatio, keepShell)
	} else {
		if firstWorkerID != "" {
			_ = s.Client.ResizePane(targetSessionID, "horizontal", leadBlock.ID, firstWorkerID, leadWorkerRatio)
		}
		if boardBlock.ID != "" {
			_ = s.Client.ResizePane(targetSessionID, "horizontal", boardBlock.ID, leadBlock.ID, float64(boardRatio)/100.0)
		}
		_ = s.Client.FocusWindow(targetSessionID, targetWindowID)
	}

	// Persist new bindings atomically.
	registry, err = state.Open(s.Paths.StateDir)
	if err != nil {
		return ResumeResult{}, err
	}
	defer registry.Close()

	now := time.Now().UTC()
	stored := registry.Tasks[task.ID]
	if stored == nil {
		stored = cloneTask(task)
		registry.Tasks[task.ID] = stored
	}
	// Mark any previous Agent entries for this task released.
	for _, a := range registry.Agents {
		if taskMatchesAgent(stored, a) && !a.Released {
			a.Released = true
		}
	}

	paneResults := make([]ResumePaneResult, 0, len(planned))
	restoredBlocks := append([]rex.Block{leadBlock}, workerBlocks...)
	updatedByAlias := map[string]state.TaskPane{}

	for i, pp := range planned {
		blk := restoredBlocks[i]
		lifecycle := pp.pane.Lifecycle
		if lifecycle == "" {
			lifecycle = "teammate"
		}
		agent := &state.Agent{
			Project:        rec.Key,
			Root:           rec.Root,
			Task:           stored.ID,
			TaskID:         stored.ID,
			PaneToken:      pp.paneToken,
			AgentSessionID: pp.agentSessionID,
			Model:          pp.pane.Model,
			Reasoning:      pp.pane.Reasoning,
			Permission:     pp.pane.Permission,
			WorkDir:        pp.workDir,
			Repo:           pp.pane.Repo,
			Session:        targetSessionID,
			Window:         targetWindowID,
			Block:          blk.ID,
			Alias:          pp.pane.Alias,
			Lead:           pp.pane.Lead,
			Manual:         inPlace || stored.Manual,
			Lifecycle:      lifecycle,
			Harness:        pp.pane.Harness,
			Phase:          "ready",
			Updated:        now,
		}
		if pp.pane.Lead && boardBlock.ID != "" {
			agent.BoardBlock = boardBlock.ID
			agent.BoardRatio = boardRatio
		}
		registry.Agents[blk.ID] = agent

		updatedPane := pp.pane
		updatedPane.BlockID = blk.ID
		updatedPane.PaneToken = pp.paneToken
		updatedPane.AgentSessionID = pp.agentSessionID
		updatedPane.ContextFile = pp.contextFile
		updatedPane.WorkDir = pp.workDir
		updatedPane.Closed = false
		if !pp.resumedChat {
			updatedPane.StartedAt = now
		}
		updatedByAlias[updatedPane.Alias] = updatedPane

		paneResults = append(paneResults, ResumePaneResult{
			Alias:          pp.pane.Alias,
			Harness:        pp.pane.Harness,
			BlockID:        blk.ID,
			AgentSessionID: pp.agentSessionID,
			ResumedChat:    pp.resumedChat,
			FallbackReason: pp.fallbackReason,
			Command:        pp.command,
		})
	}

	// Update stored.Panes in place so un-restored closed panes remain recorded for --all-panes.
	for i := range stored.Panes {
		if upd, ok := updatedByAlias[stored.Panes[i].Alias]; ok {
			stored.Panes[i] = upd
			delete(updatedByAlias, upd.Alias)
		}
	}
	for _, extra := range updatedByAlias {
		stored.Panes = append(stored.Panes, extra)
	}
	stored.SessionID = targetSessionID
	stored.WindowID = targetWindowID
	stored.Manual = inPlace || stored.Manual
	stored.Status = state.TaskStatusActive
	stored.Layout.ShowBoard = boardBlock.ID != ""
	stored.Layout.BoardBlock = boardBlock.ID
	stored.Layout.BoardRatio = boardRatio
	stored.Layout.KeepShell = keepShell
	stored.Layout.LeadWorkerRatio = leadWorkerRatio
	stored.UpdatedAt = now
	stored.ResumedAt = now
	stored.ResumeCount++

	if err := registry.Save(); err != nil {
		return ResumeResult{}, err
	}
	return ResumeResult{
		Task:         cloneTask(stored),
		InPlace:      inPlace,
		SessionID:    targetSessionID,
		WindowID:     targetWindowID,
		BoardBlockID: boardBlock.ID,
		Panes:        paneResults,
	}, nil
}

func (s *Scheduler) spawnBoardBlock(sessionID, windowID, anchorID string, ratio int, label, cwd string, env map[string]string, root, pinTeamFile string) (rex.Block, error) {
	binary, execErr := os.Executable()
	if execErr != nil || binary == "" {
		binary = "rex-ade"
	}
	boardEnv := make(map[string]string, len(env))
	for k, v := range env {
		boardEnv[k] = v
	}
	boardCmd := []string{binary, "board", "--session", sessionID, "--window", windowID, "--root", root}
	if pinTeamFile != "" {
		boardCmd = append(boardCmd, "--team-file", pinTeamFile)
	}
	return s.Client.SplitBlock(rex.SplitRequest{
		SessionID:   sessionID,
		WindowID:    windowID,
		AnchorBlock: anchorID,
		Direction:   "left",
		Ratio:       ratio,
		Label:       label,
		Cwd:         cwd,
		Command:     boardCmd,
		Env:         boardEnv,
		Focus:       false,
	})
}

func replacePaneMarker(text, newToken string) string {
	marker := session.FormatMarker(newToken)
	start := strings.Index(text, "[rex-ade-pane:")
	if start >= 0 {
		if end := strings.IndexByte(text[start:], ']'); end >= 0 {
			return text[:start] + marker + text[start+end+1:]
		}
	}
	return strings.TrimRight(text, "\n") + " " + marker
}

// RenameTask sets a new display name on a task.
func (s *Scheduler) RenameTask(query, newName string) (*state.Task, error) {
	newName = strings.TrimSpace(newName)
	if newName == "" {
		return nil, fmt.Errorf("new task name cannot be empty")
	}
	registry, err := state.Open(s.Paths.StateDir)
	if err != nil {
		return nil, err
	}
	defer registry.Close()
	t, err := registry.FindTask(query)
	if err != nil {
		return nil, err
	}
	t.Name = newName
	t.UpdatedAt = time.Now().UTC()
	if err := registry.Save(); err != nil {
		return nil, err
	}
	return cloneTask(t), nil
}

// ArchiveTask marks a non-active task as archived (hiding it from default resume pickers).
func (s *Scheduler) ArchiveTask(query string) (*state.Task, error) {
	_, _, err := s.ReconcileTasks(session.DiscoverOptions{})
	if err != nil {
		return nil, err
	}
	registry, err := state.Open(s.Paths.StateDir)
	if err != nil {
		return nil, err
	}
	defer registry.Close()
	t, err := registry.FindTask(query)
	if err != nil {
		return nil, err
	}
	if t.Status == state.TaskStatusActive {
		return nil, fmt.Errorf("task %q is still active; close its tab first", t.DisplayName())
	}
	t.Status = state.TaskStatusArchived
	t.UpdatedAt = time.Now().UTC()
	if err := registry.Save(); err != nil {
		return nil, err
	}
	return cloneTask(t), nil
}

// DeleteTask removes a task record from registry.json (refusing active tasks unless force is true).
func (s *Scheduler) DeleteTask(query string, force bool) (*state.Task, error) {
	_, _, err := s.ReconcileTasks(session.DiscoverOptions{})
	if err != nil {
		return nil, err
	}
	registry, err := state.Open(s.Paths.StateDir)
	if err != nil {
		return nil, err
	}
	defer registry.Close()
	t, err := registry.FindTask(query)
	if err != nil {
		return nil, err
	}
	if t.Status == state.TaskStatusActive && !force {
		return nil, fmt.Errorf("task %q is still active; close its tab first or pass --force", t.DisplayName())
	}
	cp := cloneTask(t)
	delete(registry.Tasks, t.ID)
	if err := registry.Save(); err != nil {
		return nil, err
	}
	return cp, nil
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
