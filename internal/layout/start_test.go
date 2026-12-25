package layout

import (
	"fmt"
	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/mailbox"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeTaskTeamDoc(t *testing.T, path, lead, boardLine string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	doc := fmt.Sprintf(`---
version: 1
layout:
  mode: sidebar
  max_panes: 3
  board_ratio: 16
%slead: %s
members:
  %s:
    harness: codex
    model: default
    reasoning: high
    permission: full
    lifecycle: teammate
    role: Lead
  coder:
    harness: codex
    model: default
    reasoning: medium
    permission: full
    lifecycle: teammate
    role: Coder
  reviewer:
    harness: codex
    model: default
    reasoning: high
    permission: full
    lifecycle: teammate
    readonly: true
    role: Reviewer
workflow:
  - "user -> %s: requirements"
  - "%s -> coder: implement"
  - "%s -> reviewer: review"
---
`, boardLine, lead, lead, lead, lead, lead)
	if err := os.WriteFile(path, []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
}

type splitRecorder struct {
	*rex.MockClient
	requests []rex.SplitRequest
}

func (client *splitRecorder) SplitBlock(request rex.SplitRequest) (rex.Block, error) {
	client.requests = append(client.requests, request)
	return client.MockClient.SplitBlock(request)
}
func TestStartInManualTabs(testingContext *testing.T) {
	root := testingContext.TempDir()
	paths := config.NewPaths(root+"/config", root+"/state")
	registry, err := config.LoadHarnessRegistry("", testLookPath("codex"))
	if err != nil {
		testingContext.Fatal(err)
	}
	client := &splitRecorder{MockClient: rex.NewMockClient()}
	scheduler := Scheduler{Client: client, Paths: paths, Registry: registry}
	manager := mailbox.Manager{Client: client, Paths: paths}
	session, _ := client.CreateSession("personal", root)
	first, anchor, _ := client.CreateWindow(session.ID, "one", root, nil, nil)
	_, other, _ := client.CreateWindow(session.ID, "two", root, nil, nil)
	_ = client.SetBlockLabel(anchor.ID, "shell")
	_ = client.SetBlockLabel(other.ID, "shell")
	// Without --team, pre-spawning roles on a blank task tab must fail with no panes opened.
	if _, err := scheduler.Start(anchor.ID, root, []string{"@unknown"}); err == nil || len(client.Blocks) != 2 {
		testingContext.Fatal("expected blank tab pre-spawn error without opening panes")
	}
	started, err := scheduler.Start(anchor.ID, root, nil)
	if err != nil || len(started) != 1 {
		testingContext.Fatal(started, err)
	}
	if started[0].Label != "@lead" {
		testingContext.Fatalf("expected default blank tab lead @lead, got %q", started[0].Label)
	}
	if _, err := scheduler.Start(anchor.ID, root, nil); err == nil {
		testingContext.Fatal("duplicate team")
	}
	if len(client.requests) != 2 {
		testingContext.Fatalf("expected lead + board splits, got %d", len(client.requests))
	}
	leadReq, boardReq := client.requests[0], client.requests[1]
	leadCmdJoined := strings.Join(leadReq.Command, " ")
	if leadReq.Direction != "left" || leadReq.Ratio != 72 || leadReq.AnchorBlock != anchor.ID || !leadReq.Focus || !strings.Contains(leadCmdJoined, "blank Rex group chat tab") || !strings.Contains(leadCmdJoined, "SKILL.md") || strings.Contains(leadCmdJoined, "Workflow:") || !strings.Contains(leadCmdJoined, "NEVER send user-facing status summaries or spawn/ready announcements") {
		testingContext.Fatalf("unexpected blank lead split request: %+v", leadReq)
	}
	taskTeamFile := leadReq.Env["REX_ADE_TEAM_FILE"]
	if taskTeamFile == "" {
		testingContext.Fatalf("expected REX_ADE_TEAM_FILE in lead env, got %+v", leadReq.Env)
	}
	if boardReq.Direction != "left" || boardReq.Ratio != 16 || boardReq.AnchorBlock != started[0].ID || boardReq.Focus || boardReq.Label != "workflow" || len(boardReq.Command) < 2 || boardReq.Command[1] != "board" || !strings.Contains(strings.Join(boardReq.Command, " "), "--team-file "+taskTeamFile) {
		testingContext.Fatalf("unexpected board split request: %+v", boardReq)
	}
	if _, exists := client.Blocks[anchor.ID]; exists {
		testingContext.Fatalf("expected launcher shell %s to be closed by default", anchor.ID)
	}
	if len(client.Resizes) < 2 {
		testingContext.Fatalf("expected pre- and post-close board resizes, got %+v", client.Resizes)
	}
	for _, r := range client.Resizes {
		if r.Direction != "horizontal" || r.AfterBlockID != started[0].ID || r.Ratio != 0.16 {
			testingContext.Fatalf("unexpected initial resize call: %+v", r)
		}
	}
	record, err := paths.RegisterProject(root)
	if err != nil {
		testingContext.Fatal(err)
	}
	// Before team.md is authored, spawning must fail cleanly.
	if _, err := scheduler.SpawnMember(record, SpawnOptions{SessionID: session.ID, WindowID: first.ID, Member: "coder"}); err == nil {
		testingContext.Fatal("expected spawn to fail before team.md is authored")
	}
	// Simulate @lead authoring this tab's isolated team.md.
	writeTaskTeamDoc(testingContext, taskTeamFile, "lead", "")

	resizesBeforeSpawn := len(client.Resizes)
	spawned, err := scheduler.SpawnMember(record, SpawnOptions{SessionID: session.ID, WindowID: first.ID, Member: "coder"})
	if err != nil {
		testingContext.Fatal(err)
	}
	if got := client.requests[len(client.requests)-1]; got.AnchorBlock != started[0].ID || got.Direction != "right" || got.Ratio != 35 {
		testingContext.Fatalf("expected worker anchored right of lead with ratio 35, got %+v", got)
	}
	spawnResizes := client.Resizes[resizesBeforeSpawn:]
	if len(spawnResizes) != 2 || spawnResizes[0].BeforeBlockID != started[0].ID || spawnResizes[0].AfterBlockID != spawned.Block.ID || spawnResizes[0].Ratio != 0.65 || spawnResizes[1].AfterBlockID != started[0].ID || spawnResizes[1].Ratio != 0.16 {
		testingContext.Fatalf("expected lead/worker (0.65) and board (0.16) resizes after spawn, got %+v", spawnResizes)
	}
	started = append(started, spawned.Block)

	// A second tab in the same project still starts as an isolated blank group chat.
	beforeSecond := len(client.requests)
	secondBlank, err := scheduler.Start(other.ID, root, nil)
	if err != nil || len(secondBlank) != 1 || secondBlank[0].Label != "@lead" {
		testingContext.Fatalf("expected isolated blank second tab, got %+v err=%v", secondBlank, err)
	}
	secondTeamFile := client.requests[beforeSecond].Env["REX_ADE_TEAM_FILE"]
	if secondTeamFile == "" || secondTeamFile == taskTeamFile {
		testingContext.Fatalf("expected distinct per-task team file, first=%q second=%q", taskTeamFile, secondTeamFile)
	}
	if _, err := scheduler.SpawnMember(record, SpawnOptions{SessionID: session.ID, WindowID: secondBlank[0].WindowID, Member: "coder"}); err == nil {
		testingContext.Fatal("expected second blank tab not to inherit first tab's team.md")
	}
	if _, exists := client.Blocks[other.ID]; exists {
		testingContext.Fatalf("expected launcher shell %s to be closed by default", other.ID)
	}

	// Explicit --team allows pre-spawning members in a new tab.
	_, third, _ := client.CreateWindow(session.ID, "three", root, nil, nil)
	explicitTeamFile := filepath.Join(root, "explicit-team.md")
	writeTaskTeamDoc(testingContext, explicitTeamFile, "architect", "")
	thirdStarted, err := scheduler.StartWithOptions(third.ID, root, []string{"@coder"}, StartOptions{TeamFile: explicitTeamFile})
	if err != nil || len(thirdStarted) != 2 {
		testingContext.Fatalf("expected explicit --team start to launch lead + coder, got %+v err=%v", thirdStarted, err)
	}
	if len(client.Windows) != 3 || len(client.Sessions) != 1 {
		testingContext.Fatal("changed windows or sessions unexpectedly")
	}
	for _, request := range client.requests {
		if len(request.Command) >= 2 && request.Command[1] == "board" {
			continue
		}
		if !strings.Contains(strings.Join(request.Command, " "), "--dangerously-bypass-approvals-and-sandbox") {
			testingContext.Fatal("missing Codex full permissions")
		}
	}
	worker, err := manager.ResolveAlias(session.ID, first.ID, "@coder")
	if err != nil || worker.ID != started[1].ID {
		testingContext.Fatal(worker, err)
	}
	for _, block := range started {
		block.ProgramStatus = rex.StatusIdle
		client.Blocks[block.ID] = block
	}
	sent, err := manager.Send(mailbox.Message{FromBlock: started[0].ID, ToBlock: worker.ID, Body: "review", ExpectReply: true})
	if err != nil || !sent.Delivered {
		testingContext.Fatal(sent, err)
	}
	reply, err := manager.Reply(sent.Message.ID, worker.ID, "@coder", "done")
	if err != nil || !reply.Delivered || len(client.Sent[thirdStarted[1].ID]) != 0 {
		testingContext.Fatal(reply, err)
	}
}

func TestWorkerFixture(testingContext *testing.T) {
	if os.Getenv("ADE_TEST_WORKER") == "1" {
		fmt.Print("review passed")
		os.Exit(0)
	}
}
func TestDelegateLifecycle(testingContext *testing.T) {
	root := testingContext.TempDir()
	paths := config.NewPaths(root+"/config", root+"/state")
	harnesses, err := config.LoadHarnessRegistry("", testLookPath("codex"))
	if err != nil {
		testingContext.Fatal(err)
	}
	client := &splitRecorder{MockClient: rex.NewMockClient()}
	scheduler := Scheduler{Client: client, Paths: paths, Registry: harnesses}
	session, _ := client.CreateSession("project", root)
	_, anchor, _ := client.CreateWindow(session.ID, "manual", root, nil, nil)
	_ = client.SetBlockLabel(anchor.ID, "shell")
	started, err := scheduler.Start(anchor.ID, root, nil)
	if err != nil {
		testingContext.Fatal(err)
	}
	lead := started[0]
	writeTaskTeamDoc(testingContext, client.requests[0].Env["REX_ADE_TEAM_FILE"], "lead", "")
	testingContext.Setenv("ADE_TEST_WORKER", "1")
	if _, err := scheduler.Delegate(anchor.ID, "@coder", "wrong pane", nil); err == nil {
		testingContext.Fatal("unmanaged delegation")
	}
	report, err := scheduler.Delegate(lead.ID, "@reviewer", "inspect diff", func(id string) error {
		request := client.requests[len(client.requests)-1]
		if request.Focus || request.AnchorBlock != lead.ID || request.Command[1] != "_worker" || request.Command[3] != "exec" || !strings.Contains(strings.Join(request.Command, " "), "inspect diff") {
			testingContext.Fatal(request)
		}
		if err := RunWorker(paths.StateDir, id, []string{os.Args[0], "-test.run=^TestWorkerFixture$"}); err != nil {
			return err
		}
		return client.CloseBlock(id)
	})
	if err != nil || report != "review passed" || len(client.Blocks) != 2 {
		testingContext.Fatal(report, err, len(client.Blocks))
	}
	_, err = scheduler.Delegate(lead.ID, "@coder", "fail", func(id string) error { return RunWorker(paths.StateDir, id, []string{root + "/missing", "test"}) })
	if err == nil {
		testingContext.Fatal("failure hidden")
	}
	registry, err := state.Open(paths.StateDir)
	if err != nil {
		testingContext.Fatal(err)
	}
	defer registry.Close()
	if len(registry.Results) != 2 || registry.Results[1].Phase != "failed" || registry.Results[0].Parent != lead.ID {
		testingContext.Fatal(registry.Results)
	}
}

func TestPersistentRoom(testingContext *testing.T) {
	root := testingContext.TempDir()
	paths := config.NewPaths(root+"/cfg", root+"/state")
	harnesses, err := config.LoadHarnessRegistry("", testLookPath("codex"))
	if err != nil {
		testingContext.Fatal(err)
	}
	client := rex.NewMockClient()
	scheduler := Scheduler{Client: client, Paths: paths, Registry: harnesses}
	manager := mailbox.Manager{Client: client, Paths: paths}
	session, _ := client.CreateSession("demo", root)
	window, anchor, _ := client.CreateWindow(session.ID, "team", root, nil, nil)
	_, other, _ := client.CreateWindow(session.ID, "other", root, nil, nil)
	_ = client.SetBlockLabel(anchor.ID, "shell")
	_ = client.SetBlockLabel(other.ID, "shell")
	teamFile := filepath.Join(root, "room-team.md")
	writeTaskTeamDoc(testingContext, teamFile, "lead", "")
	peers, err := scheduler.StartWithOptions(anchor.ID, root, []string{"coder", "reviewer"}, StartOptions{TeamFile: teamFile})
	if err != nil {
		testingContext.Fatal(err)
	}
	outside, err := scheduler.Start(other.ID, root, nil)
	if err != nil {
		testingContext.Fatal(err)
	}
	lead, coder, reviewer := peers[0], peers[1], peers[2]
	if err := manager.SayWithMode(coder.ID, "progress", "queue"); err != nil {
		testingContext.Fatal(err)
	}
	for _, peer := range []rex.Block{lead, reviewer} {
		message, err := manager.Listen(peer.ID, time.Second)
		if err != nil || message.Body != "progress" {
			testingContext.Fatal(message, err)
		}
	}
	_, messages, err := manager.Room(outside[0].ID)
	if err != nil || len(messages) != 0 {
		testingContext.Fatal("leak", err)
	}
	record, err := paths.RegisterProject(root)
	if err != nil {
		testingContext.Fatal(err)
	}
	for _, body := range []string{"first", "continue"} {
		reused, err := scheduler.SpawnMember(record, SpawnOptions{SessionID: session.ID, WindowID: window.ID, Member: "coder"})
		if err != nil || !reused.Reused || reused.Block.ID != coder.ID {
			testingContext.Fatal(reused, err)
		}
		if _, err := manager.Send(mailbox.Message{FromBlock: lead.ID, ToBlock: coder.ID, Body: body, Mode: "queue"}); err != nil {
			testingContext.Fatal(err)
		}
		received, err := manager.Listen(coder.ID, time.Second)
		if err != nil || received.Body != body {
			testingContext.Fatal(received, err)
		}
		registry, err := state.Open(paths.StateDir)
		if err != nil {
			testingContext.Fatal(err)
		}
		agent := registry.Agents[coder.ID]
		if err := registry.FinishTurn(agent, "accepted", ""); err != nil {
			testingContext.Fatal(err)
		}
		if err := registry.FinishTurn(agent, "completed", body); err != nil {
			testingContext.Fatal(err)
		}
		if err := registry.Save(); err != nil {
			testingContext.Fatal(err)
		}
		registry.Close()
	}
}

func TestStartBoardOptions(t *testing.T) {
	root := t.TempDir()
	paths := config.NewPaths(root+"/cfg", root+"/state")
	harnesses, err := config.LoadHarnessRegistry("", testLookPath("codex"))
	if err != nil {
		t.Fatal(err)
	}
	client := &splitRecorder{MockClient: rex.NewMockClient()}
	scheduler := Scheduler{Client: client, Paths: paths, Registry: harnesses}
	session, _ := client.CreateSession("opts", root)
	_, a1, _ := client.CreateWindow(session.ID, "w1", root, nil, nil)
	_, a2, _ := client.CreateWindow(session.ID, "w2", root, nil, nil)
	_, a3, _ := client.CreateWindow(session.ID, "w3", root, nil, nil)
	_, a4, _ := client.CreateWindow(session.ID, "w4", root, nil, nil)
	for _, a := range []rex.Block{a1, a2, a3, a4} {
		_ = client.SetBlockLabel(a.ID, "shell")
	}

	if _, err := scheduler.StartWithOptions(a1.ID, root, nil, StartOptions{BoardRatio: 80}); err == nil || len(client.requests) != 0 {
		t.Fatalf("expected invalid board ratio error with no splits, err=%v reqs=%d", err, len(client.requests))
	}

	if _, err := scheduler.StartWithOptions(a1.ID, root, nil, StartOptions{NoBoard: true}); err != nil {
		t.Fatal(err)
	}
	if len(client.requests) != 1 || client.requests[0].Direction != "left" || client.requests[0].Ratio != 72 {
		t.Fatalf("expected only lead split with NoBoard=true, got %+v", client.requests)
	}
	if _, exists := client.Blocks[a1.ID]; exists {
		t.Fatalf("expected launcher shell a1 to be closed by default")
	}

	if _, err := scheduler.StartWithOptions(a2.ID, root, nil, StartOptions{BoardRatio: 20}); err != nil {
		t.Fatal(err)
	}
	if len(client.requests) != 3 || client.requests[2].Direction != "left" || client.requests[2].Ratio != 20 {
		t.Fatalf("expected custom ratio 20 board split, got %+v", client.requests)
	}
	if _, exists := client.Blocks[a2.ID]; exists {
		t.Fatalf("expected launcher shell a2 to be closed by default")
	}

	resizesBeforeKeep := len(client.Resizes)
	keepStarted, err := scheduler.StartWithOptions(a4.ID, root, nil, StartOptions{KeepShell: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := client.Blocks[a4.ID]; !exists {
		t.Fatalf("expected launcher shell a4 to stay open with KeepShell=true")
	}
	keepResizes := client.Resizes[resizesBeforeKeep:]
	if len(keepResizes) != 2 || keepResizes[0].BeforeBlockID != keepStarted[0].ID || keepResizes[0].AfterBlockID != a4.ID || keepResizes[0].Ratio != 0.76 {
		t.Fatalf("expected outer keep-shell resize 0.76, got %+v", keepResizes)
	}
	wantInner := 0.16 / 0.76
	if keepResizes[1].AfterBlockID != keepStarted[0].ID || keepResizes[1].Ratio != wantInner {
		t.Fatalf("expected inner board resize %v, got %+v", wantInner, keepResizes[1])
	}

	teamFile := filepath.Join(root, "no-board-team.md")
	writeTaskTeamDoc(t, teamFile, "architect", "  board: false\n")
	before := len(client.requests)
	if _, err := scheduler.StartWithOptions(a3.ID, root, nil, StartOptions{TeamFile: teamFile}); err != nil {
		t.Fatal(err)
	}
	if len(client.requests)-before != 1 || client.requests[before].Direction != "left" {
		t.Fatalf("expected team.md board=false to skip board split, got %+v", client.requests[before:])
	}
	if _, exists := client.Blocks[a3.ID]; exists {
		t.Fatalf("expected launcher shell a3 to be closed by default")
	}
}

func TestAgyAccessDirsOnNonFullPermission(t *testing.T) {
	root := t.TempDir()
	paths := config.NewPaths(root+"/cfg", root+"/state")
	harnesses, err := config.LoadHarnessRegistry("", testLookPath("codex", "agy"))
	if err != nil {
		t.Fatal(err)
	}
	client := &splitRecorder{MockClient: rex.NewMockClient()}
	scheduler := Scheduler{Client: client, Paths: paths, Registry: harnesses}
	ses, _ := client.CreateSession("agy-dirs", root)
	win, anchor, _ := client.CreateWindow(ses.ID, "w1", root, nil, nil)
	_ = client.SetBlockLabel(anchor.ID, "shell")

	teamFile := filepath.Join(root, "agy-team.md")
	doc := `---
version: 1
layout:
  mode: sidebar
  max_panes: 3
lead: lead
members:
  lead:
    harness: codex
    model: default
    reasoning: high
    permission: full
    lifecycle: teammate
  ro_researcher:
    harness: agy
    model: default
    reasoning: high
    permission: readonly
    lifecycle: teammate
    readonly: true
  full_researcher:
    harness: agy
    model: default
    reasoning: high
    permission: full
    lifecycle: teammate
    readonly: true
---
`
	if err := os.WriteFile(teamFile, []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := scheduler.StartWithOptions(anchor.ID, root, nil, StartOptions{TeamFile: teamFile, NoBoard: true}); err != nil {
		t.Fatal(err)
	}
	rec, err := paths.RegisterProject(root)
	if err != nil {
		t.Fatal(err)
	}

	roRes, err := scheduler.SpawnMember(rec, SpawnOptions{SessionID: ses.ID, WindowID: win.ID, TeamFile: teamFile, Member: "ro_researcher"})
	if err != nil {
		t.Fatal(err)
	}
	roCmd := strings.Join(roRes.Command, " ")
	if !strings.Contains(roCmd, "--add-dir "+paths.ConfigDir) || !strings.Contains(roCmd, "--add-dir "+paths.StateDir) {
		t.Fatalf("expected non-full agy spawn to include --add-dir for config and state, got: %s", roCmd)
	}

	fullRes, err := scheduler.SpawnMember(rec, SpawnOptions{SessionID: ses.ID, WindowID: win.ID, TeamFile: teamFile, Member: "full_researcher"})
	if err != nil {
		t.Fatal(err)
	}
	fullCmd := strings.Join(fullRes.Command, " ")
	if strings.Contains(fullCmd, "--add-dir") {
		t.Fatalf("expected full agy spawn not to include --add-dir, got: %s", fullCmd)
	}
}
