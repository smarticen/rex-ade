package layout

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/mailbox"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/session"
	"github.com/smarticen/rex-ade/internal/state"
)

func setupMixedTeam(t *testing.T) (string, config.Paths, *splitRecorder, *Scheduler, *mailbox.Manager, string) {
	t.Helper()
	root := t.TempDir()
	paths := config.NewPaths(filepath.Join(root, "cfg"), filepath.Join(root, "state"))
	reg, err := config.LoadHarnessRegistry("", testLookPath("codex", "claude"))
	if err != nil {
		t.Fatal(err)
	}
	rec, err := paths.RegisterProject(root)
	if err != nil {
		t.Fatal(err)
	}
	teamFile := paths.TaskTeamFilePath(rec.Key, "mixed-team")
	if err := os.MkdirAll(filepath.Dir(teamFile), 0o755); err != nil {
		t.Fatal(err)
	}
	teamDoc := `---
version: 1
layout:
  mode: sidebar
  max_panes: 3
  board_ratio: 16
lead: architect
members:
  architect:
    harness: codex
    model: gpt-5.3-codex
    reasoning: high
    permission: full
    lifecycle: teammate
    role: Lead
  coder:
    harness: claude
    model: claude-sonnet-4-6
    reasoning: medium
    permission: full
    lifecycle: teammate
    role: Coder
  reviewer:
    harness: codex
    model: gpt-5.3-codex
    reasoning: xhigh
    permission: full
    lifecycle: teammate
    readonly: true
    role: Reviewer
---
`
	if err := os.WriteFile(teamFile, []byte(teamDoc), 0o644); err != nil {
		t.Fatal(err)
	}
	client := &splitRecorder{MockClient: rex.NewMockClient()}
	sched := &Scheduler{Client: client, Paths: paths, Registry: reg}
	mb := &mailbox.Manager{Client: client, Paths: paths}
	return root, paths, client, sched, mb, teamFile
}

func writeFakeCodexRollout(t *testing.T, codexHome, sessionID, token string) string {
	t.Helper()
	now := time.Now().Local()
	dir := filepath.Join(codexHome, "sessions", now.Format("2006"), now.Format("01"), now.Format("02"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "rollout-"+sessionID+".jsonl")
	content := fmt.Sprintf(
		"{\"type\":\"session_meta\",\"payload\":{\"id\":\"%s\"}}\n{\"type\":\"response_item\",\"payload\":{\"content\":\"%s\"}}\n",
		sessionID, session.FormatMarker(token),
	)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeFakeClaudeTranscript(t *testing.T, claudeHome, sessionID string) {
	t.Helper()
	dir := filepath.Join(claudeHome, "projects", "-tmp-proj")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, sessionID+".jsonl"), []byte("{\"type\":\"user\"}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestResumeInPlaceWithSessionCorrelationAndChatHistory(t *testing.T) {
	root, paths, client, sched, mb, teamFile := setupMixedTeam(t)
	codexHome := t.TempDir()
	claudeHome := t.TempDir()
	sOpts := session.DiscoverOptions{CodexHome: codexHome, ClaudeHome: claudeHome}

	ses, _ := client.CreateSession("dev", root)
	_, anchor1, _ := client.CreateWindow(ses.ID, "tab1", root, nil, nil)

	started, err := sched.StartWithOptions(anchor1.ID, root, []string{"@coder", "@reviewer"}, StartOptions{TaskName: "auth-refactor", TeamFile: teamFile})
	if err != nil {
		t.Fatal(err)
	}
	if len(started) != 3 {
		t.Fatalf("expected 3 panes, got %d", len(started))
	}

	// Simulate pre-close chat history.
	for _, b := range started {
		b.ProgramStatus = rex.StatusIdle
		client.Blocks[b.ID] = b
	}
	if _, err := mb.Send(mailbox.Message{FromBlock: started[0].ID, ToBlock: started[1].ID, Body: "implement token refresh"}); err != nil {
		t.Fatal(err)
	}

	// Write fake native session transcripts for both codex panes and the claude pane.
	registry, err := state.Open(paths.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	task := registry.Tasks["auth-refactor"]
	if task == nil || len(task.Panes) != 3 {
		registry.Close()
		t.Fatalf("expected recorded task with 3 panes, got %+v", task)
	}
	leadTok := task.Panes[0].PaneToken
	claudeID := task.Panes[1].AgentSessionID
	revTok := task.Panes[2].PaneToken
	registry.Close()

	codexLeadID := "01a2a7a5-1111-77a3-8dc7-000000000001"
	codexRevID := "01a2a7a5-2222-77a3-8dc7-000000000002"
	leadRollout := writeFakeCodexRollout(t, codexHome, codexLeadID, leadTok)
	revRollout := writeFakeCodexRollout(t, codexHome, codexRevID, revTok)
	sOpts.CodexSQLiteQuery = func(_ string, _ []string, _ int64) ([]session.CodexThreadRow, error) {
		return []session.CodexThreadRow{
			{ID: codexLeadID, RolloutPath: leadRollout},
			{ID: codexRevID, RolloutPath: revRollout},
		}, nil
	}
	writeFakeClaudeTranscript(t, claudeHome, claudeID)

	// Reconcile while still alive discovers both Codex rollout IDs distinctly!
	tasks, rexOK, err := sched.ReconcileTasks(sOpts)
	if err != nil || !rexOK || len(tasks) != 1 {
		t.Fatalf("ReconcileTasks failed: tasks=%d rexOK=%v err=%v", len(tasks), rexOK, err)
	}
	if tasks[0].Status != state.TaskStatusActive {
		t.Fatalf("expected task active, got %s", tasks[0].Status)
	}
	linked, total := tasks[0].LinkedSessionCount()
	if linked != 3 || total != 3 {
		t.Fatalf("expected 3/3 linked sessions, got %d/%d", linked, total)
	}

	// User manually closes the tab in Rex!
	_ = client.CloseWindow(anchor1.WindowID)

	tasks, _, err = sched.ReconcileTasks(sOpts)
	if err != nil {
		t.Fatal(err)
	}
	if tasks[0].Status != state.TaskStatusClosed || tasks[0].ActivePaneCount() != 3 {
		t.Fatalf("expected closed task preserving all 3 panes, got status=%s panes=%d", tasks[0].Status, tasks[0].ActivePaneCount())
	}

	// Resume in-place inside a fresh empty tab.
	_, anchor2, _ := client.CreateWindow(ses.ID, "fresh", root, nil, nil)
	beforeReqs := len(client.requests)
	res, err := sched.ResumeTask(ResumeOptions{
		TaskQuery:    "auth-refactor",
		CurrentBlock: anchor2.ID,
		SessionOpts:  sOpts,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.InPlace || res.AlreadyActive || len(res.Panes) != 3 {
		t.Fatalf("unexpected ResumeResult: %+v", res)
	}
	if _, exists := client.Blocks[anchor2.ID]; exists {
		t.Fatal("expected launcher shell to be closed after in-place resume")
	}

	// Verify exact resume commands passed to Rex SplitBlock.
	newReqs := client.requests[beforeReqs:]
	if len(newReqs) != 4 {
		t.Fatalf("expected lead + board + 2 workers = 4 splits, got %d", len(newReqs))
	}
	leadCmd := strings.Join(newReqs[0].Command, " ")
	if !strings.Contains(leadCmd, "codex resume") || !strings.Contains(leadCmd, codexLeadID) {
		t.Fatalf("unexpected resumed lead command: %s", leadCmd)
	}
	if len(newReqs[1].Command) < 2 || newReqs[1].Command[1] != "board" || !strings.Contains(strings.Join(newReqs[1].Command, " "), "--team-file "+teamFile) {
		t.Fatalf("expected workflow board split with --team-file, got %+v", newReqs[1])
	}
	coderCmd := strings.Join(newReqs[2].Command, " ")
	if !strings.Contains(coderCmd, "claude --resume "+claudeID) {
		t.Fatalf("unexpected resumed coder command: %s", coderCmd)
	}
	revCmd := strings.Join(newReqs[3].Command, " ")
	if !strings.Contains(revCmd, "codex resume") || !strings.Contains(revCmd, codexRevID) {
		t.Fatalf("unexpected resumed reviewer command: %s", revCmd)
	}
	// Verify post-resume worker layout order: coder right of lead, reviewer down from coder.
	if newReqs[2].Direction != "right" || newReqs[3].Direction != "down" {
		t.Fatalf("expected right/down worker layout, got %s/%s", newReqs[2].Direction, newReqs[3].Direction)
	}

	// Verify post-resume chat history is preserved and new messaging works.
	newLead := res.Panes[0].BlockID
	newCoder := res.Panes[1].BlockID
	b := client.Blocks[newCoder]
	b.ProgramStatus = rex.StatusIdle
	client.Blocks[newCoder] = b
	if _, err := mb.Send(mailbox.Message{FromBlock: newLead, ToBlock: newCoder, Body: "continue from earlier"}); err != nil {
		t.Fatal(err)
	}
	_, history, err := mb.Room(newLead)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 2 || history[0].Body != "implement token refresh" || history[1].Body != "continue from earlier" {
		t.Fatalf("expected preserved + new chat history, got %+v", history)
	}
}

func TestResumeIndividualPaneCloseAndBoardClose(t *testing.T) {
	root, _, client, sched, _, teamFile := setupMixedTeam(t)
	sOpts := session.DiscoverOptions{CodexHome: t.TempDir(), ClaudeHome: t.TempDir(), SkipVerify: true}
	ses, _ := client.CreateSession("dev", root)
	_, anchor1, _ := client.CreateWindow(ses.ID, "tab1", root, nil, nil)

	started, err := sched.StartWithOptions(anchor1.ID, root, []string{"@coder", "@reviewer"}, StartOptions{TaskName: "partial", TeamFile: teamFile})
	if err != nil {
		t.Fatal(err)
	}

	// User manually closes @reviewer AND the workflow board pane while tab stays open.
	_ = client.CloseBlock(started[2].ID)
	tasks, _, err := sched.ReconcileTasks(sOpts)
	if err != nil {
		t.Fatal(err)
	}
	if tasks[0].Layout.BoardBlock != "" {
		_ = client.CloseBlock(tasks[0].Layout.BoardBlock)
	}
	if _, _, err := sched.ReconcileTasks(sOpts); err != nil {
		t.Fatal(err)
	}

	// Now user closes the entire tab.
	_ = client.CloseWindow(anchor1.WindowID)
	tasks, _, err = sched.ReconcileTasks(sOpts)
	if err != nil {
		t.Fatal(err)
	}
	if tasks[0].Layout.ShowBoard {
		t.Fatal("expected ShowBoard=false after user closed workflow pane")
	}
	if tasks[0].ActivePaneCount() != 2 {
		t.Fatalf("expected 2 surviving panes, got %d", tasks[0].ActivePaneCount())
	}

	// Default resume restores ONLY @architect and @coder, and NO board pane.
	res, err := sched.ResumeTask(ResumeOptions{TaskQuery: "partial", SessionOpts: sOpts})
	if err != nil {
		t.Fatal(err)
	}
	if res.InPlace || res.BoardBlockID != "" || len(res.Panes) != 2 {
		t.Fatalf("expected new-tab restore with 2 panes and no board, got %+v", res)
	}

	// Close again and resume with AllPanes=true -> restores all 3 panes!
	_ = client.CloseWindow(res.WindowID)
	resAll, err := sched.ResumeTask(ResumeOptions{TaskQuery: "partial", AllPanes: true, SessionOpts: sOpts})
	if err != nil {
		t.Fatal(err)
	}
	if len(resAll.Panes) != 3 {
		t.Fatalf("expected AllPanes=true to restore 3 panes, got %d", len(resAll.Panes))
	}
}

func TestResumeSmartPlacementFocusActiveAndFallback(t *testing.T) {
	root, _, client, sched, _, teamFile := setupMixedTeam(t)
	sOpts := session.DiscoverOptions{CodexHome: t.TempDir(), ClaudeHome: t.TempDir()} // no transcripts on disk!
	ses, _ := client.CreateSession("dev", root)
	_, anchor1, _ := client.CreateWindow(ses.ID, "tab1", root, nil, nil)

	started, err := sched.StartWithOptions(anchor1.ID, root, []string{"@coder"}, StartOptions{TaskName: "alpha", TeamFile: teamFile})
	if err != nil {
		t.Fatal(err)
	}

	// Resuming an already-active task focuses its window instead of duplicating.
	focusRes, err := sched.ResumeTask(ResumeOptions{TaskQuery: "alpha", SessionOpts: sOpts})
	if err != nil {
		t.Fatal(err)
	}
	if !focusRes.AlreadyActive || client.FocusedWindow != anchor1.WindowID {
		t.Fatalf("expected AlreadyActive and focused window %s, got res=%+v focused=%s", anchor1.WindowID, focusRes, client.FocusedWindow)
	}

	// Close alpha, then start another team "beta" in a second tab.
	_ = client.CloseWindow(anchor1.WindowID)
	_, anchor2, _ := client.CreateWindow(ses.ID, "tab2", root, nil, nil)
	_ = client.SetBlockLabel(anchor2.ID, "shell")
	betaStarted, err := sched.StartWithOptions(anchor2.ID, root, nil, StartOptions{TaskName: "beta"})
	if err != nil {
		t.Fatal(err)
	}
	_ = started

	// --here inside busy tab must error.
	if _, err := sched.ResumeTask(ResumeOptions{TaskQuery: "alpha", CurrentBlock: betaStarted[0].ID, Here: true, SessionOpts: sOpts}); err == nil {
		t.Fatal("expected error for --here in busy tab")
	}

	// Smart default inside busy tab opens a NEW tab AND gracefully falls back since transcripts don't exist.
	res, err := sched.ResumeTask(ResumeOptions{TaskQuery: "alpha", CurrentBlock: betaStarted[0].ID, SessionOpts: sOpts})
	if err != nil {
		t.Fatal(err)
	}
	if res.InPlace || res.WindowID == anchor2.WindowID {
		t.Fatalf("expected new tab restore when current tab is busy, got %+v", res)
	}
	for _, p := range res.Panes {
		if p.ResumedChat || p.FallbackReason == "" {
			t.Fatalf("expected graceful fresh fallback with reason, got %+v", p)
		}
	}

	// Fresh flag restores without attempting chat resume.
	_ = client.CloseWindow(res.WindowID)
	freshRes, err := sched.ResumeTask(ResumeOptions{TaskQuery: "alpha", Fresh: true, NewTab: true, SessionOpts: session.DiscoverOptions{SkipVerify: true}})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range freshRes.Panes {
		if p.ResumedChat {
			t.Fatalf("expected ResumedChat=false with Fresh=true, got %+v", p)
		}
	}

	// Task management: rename, archive (reject active), delete (reject active without force).
	if _, err := sched.ArchiveTask("alpha"); err == nil {
		t.Fatal("expected error archiving active task")
	}
	if _, err := sched.DeleteTask("alpha", false); err == nil {
		t.Fatal("expected error deleting active task without force")
	}
	_ = client.CloseWindow(freshRes.WindowID)
	renamed, err := sched.RenameTask("alpha", "alpha-v2")
	if err != nil || renamed.Name != "alpha-v2" {
		t.Fatalf("RenameTask failed: %+v err=%v", renamed, err)
	}
	archived, err := sched.ArchiveTask("alpha-v2")
	if err != nil || archived.Status != state.TaskStatusArchived {
		t.Fatalf("ArchiveTask failed: %+v err=%v", archived, err)
	}
	if _, err := sched.DeleteTask("alpha-v2", false); err != nil {
		t.Fatalf("DeleteTask failed: %v", err)
	}
	if tasks, _, err := sched.ReconcileTasks(sOpts); err != nil || len(tasks) != 1 || tasks[0].ID != "beta" {
		t.Fatalf("expected only beta remaining, got %+v err=%v", tasks, err)
	}
	_ = time.Now()
}

type strictListBlocksClient struct {
	*splitRecorder
}

func (c *strictListBlocksClient) ListBlocks(sessionID, windowID string) ([]rex.Block, error) {
	if windowID != "" {
		if _, ok := c.Windows[windowID]; !ok {
			return nil, fmt.Errorf("window %q not found", windowID)
		}
	}
	return c.MockClient.ListBlocks(sessionID, windowID)
}

func TestReconcileDetectsClosedTabWhenListBlocksErrors(t *testing.T) {
	root, _, baseClient, _, _, teamFile := setupMixedTeam(t)
	client := &strictListBlocksClient{splitRecorder: baseClient}
	paths := config.NewPaths(filepath.Join(root, "cfg"), filepath.Join(root, "state"))
	reg, err := config.LoadHarnessRegistry("", testLookPath("codex", "claude"))
	if err != nil {
		t.Fatal(err)
	}
	sched := &Scheduler{Client: client, Paths: paths, Registry: reg}
	sOpts := session.DiscoverOptions{CodexHome: t.TempDir(), ClaudeHome: t.TempDir(), SkipVerify: true}

	ses, _ := client.CreateSession("dev", root)
	_, anchor1, _ := client.CreateWindow(ses.ID, "tab1", root, nil, nil)
	_, anchor2, _ := client.CreateWindow(ses.ID, "tab2", root, nil, nil)

	if _, err := sched.StartWithOptions(anchor1.ID, root, []string{"@coder"}, StartOptions{TaskName: "tab-one", TeamFile: teamFile}); err != nil {
		t.Fatal(err)
	}
	if _, err := sched.StartWithOptions(anchor2.ID, root, nil, StartOptions{TaskName: "tab-two", TeamFile: teamFile}); err != nil {
		t.Fatal(err)
	}

	// Close only tab-one while the parent session and tab-two stay alive.
	_ = client.CloseWindow(anchor1.WindowID)

	tasks, rexOK, err := sched.ReconcileTasks(sOpts)
	if err != nil || !rexOK {
		t.Fatalf("ReconcileTasks failed: rexOK=%v err=%v", rexOK, err)
	}
	byID := map[string]*state.Task{}
	for _, task := range tasks {
		byID[task.ID] = task
	}
	if byID["tab-one"] == nil || byID["tab-one"].Status != state.TaskStatusClosed || byID["tab-one"].ActivePaneCount() != 2 {
		t.Fatalf("expected tab-one closed preserving 2 panes, got %+v", byID["tab-one"])
	}
	if byID["tab-two"] == nil || byID["tab-two"].Status != state.TaskStatusActive {
		t.Fatalf("expected tab-two to remain active, got %+v", byID["tab-two"])
	}

	// Resuming tab-one restores its 2 panes cleanly.
	res, err := sched.ResumeTask(ResumeOptions{TaskQuery: "tab-one", NewTab: true, SessionOpts: sOpts})
	if err != nil || len(res.Panes) != 2 {
		t.Fatalf("expected tab-one resume with 2 panes, got res=%+v err=%v", res, err)
	}
}
