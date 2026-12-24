package layout

import (
	"fmt"
	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/mailbox"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
	"os"
	"strings"
	"testing"
	"time"
)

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
	if _, err := scheduler.Start(anchor.ID, root, []string{"@unknown"}); err == nil || len(client.Blocks) != 2 {
		testingContext.Fatal("invalid role opened panes")
	}
	started, err := scheduler.Start(anchor.ID, root, nil)
	if err != nil || len(started) != 1 {
		testingContext.Fatal(started, err)
	}
	if _, err := scheduler.Start(anchor.ID, root, nil); err == nil {
		testingContext.Fatal("duplicate team")
	}
	if len(client.requests) != 2 {
		testingContext.Fatalf("expected board + lead splits, got %d", len(client.requests))
	}
	boardReq, leadReq := client.requests[0], client.requests[1]
	if boardReq.Direction != "left" || boardReq.Ratio != 22 || boardReq.AnchorBlock != anchor.ID || boardReq.Focus || boardReq.Label != "workflow" || len(boardReq.Command) < 2 || boardReq.Command[1] != "board" {
		testingContext.Fatalf("unexpected board split request: %+v", boardReq)
	}
	if leadReq.Direction != "right" || leadReq.AnchorBlock != anchor.ID || !leadReq.Focus || !strings.Contains(strings.Join(leadReq.Command, " "), "rex-ade send") || !strings.Contains(strings.Join(leadReq.Command, " "), "Workflow:") {
		testingContext.Fatalf("unexpected lead split request: %+v", leadReq)
	}
	record, err := paths.RegisterProject(root)
	if err != nil {
		testingContext.Fatal(err)
	}
	spawned, err := scheduler.SpawnMember(record, SpawnOptions{SessionID: session.ID, WindowID: first.ID, Member: "coder"})
	if err != nil {
		testingContext.Fatal(err)
	}
	if got := client.requests[len(client.requests)-1]; got.AnchorBlock != started[0].ID || got.Direction != "right" {
		testingContext.Fatalf("expected worker anchored to lead, got %+v", got)
	}
	started = append(started, spawned.Block)
	second, err := scheduler.Start(other.ID, root, []string{"@coder"})
	if err != nil || len(second) != 2 {
		testingContext.Fatal(second, err)
	}
	if len(client.Windows) != 2 || len(client.Sessions) != 1 || client.Blocks[anchor.ID] != anchor || client.Blocks[other.ID] != other {
		testingContext.Fatal("changed existing panes")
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
	if err != nil || !reply.Delivered || len(client.Sent[second[1].ID]) != 0 {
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
	started, err := scheduler.Start(anchor.ID, root, nil)
	if err != nil {
		testingContext.Fatal(err)
	}
	lead := started[0]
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
	if err != nil || report != "review passed" || len(client.Blocks) != 3 {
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
	peers, err := scheduler.Start(anchor.ID, root, []string{"coder", "reviewer"})
	if err != nil {
		testingContext.Fatal(err)
	}
	outside, err := scheduler.Start(other.ID, root, nil)
	if err != nil {
		testingContext.Fatal(err)
	}
	lead, coder, reviewer := peers[0], peers[1], peers[2]
	if err := manager.Say(coder.ID, "progress"); err != nil {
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
		if _, err := manager.Send(mailbox.Message{FromBlock: lead.ID, ToBlock: coder.ID, Body: body}); err != nil {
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

	if _, err := scheduler.StartWithOptions(a1.ID, root, nil, StartOptions{BoardRatio: 80}); err == nil || len(client.requests) != 0 {
		t.Fatalf("expected invalid board ratio error with no splits, err=%v reqs=%d", err, len(client.requests))
	}

	if _, err := scheduler.StartWithOptions(a1.ID, root, nil, StartOptions{NoBoard: true}); err != nil {
		t.Fatal(err)
	}
	if len(client.requests) != 1 || client.requests[0].Direction != "right" {
		t.Fatalf("expected only lead split with NoBoard=true, got %+v", client.requests)
	}

	if _, err := scheduler.StartWithOptions(a2.ID, root, nil, StartOptions{BoardRatio: 20}); err != nil {
		t.Fatal(err)
	}
	if len(client.requests) != 3 || client.requests[1].Direction != "left" || client.requests[1].Ratio != 20 {
		t.Fatalf("expected custom ratio 20 board split, got %+v", client.requests)
	}

	rec, err := paths.RegisterProject(root)
	if err != nil {
		t.Fatal(err)
	}
	teamDoc := `---
version: 1
layout:
  mode: sidebar
  max_panes: 3
  board: false
lead: architect
members:
  architect:
    harness: codex
    role: Lead
---
`
	if err := os.WriteFile(rec.TeamFile, []byte(teamDoc), 0o644); err != nil {
		t.Fatal(err)
	}
	before := len(client.requests)
	if _, err := scheduler.Start(a3.ID, root, nil); err != nil {
		t.Fatal(err)
	}
	if len(client.requests)-before != 1 || client.requests[before].Direction != "right" {
		t.Fatalf("expected team.md board=false to skip board split, got %+v", client.requests[before:])
	}
}
