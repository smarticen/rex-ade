package mailbox

import (
	"github.com/smarticen/rex-ade/internal/state"
	"path/filepath"
	"strings"
	"testing"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/rex"
)

func TestCollisionSafeQueueAndFlushAndReply(t *testing.T) {
	tmp := t.TempDir()
	paths := config.NewPaths(filepath.Join(tmp, "cfg"), filepath.Join(tmp, "state"))
	mc := rex.NewMockClient()

	ses, _ := mc.CreateSession("proj:demo", tmp)
	win, lead, _ := mc.CreateWindow(ses.ID, "task:fix", tmp, nil, nil)
	_ = mc.SetBlockLabel(lead.ID, "@architect")
	// Lead is idle
	lb := mc.Blocks[lead.ID]
	lb.ProgramStatus = rex.StatusIdle
	mc.Blocks[lead.ID] = lb

	// Reviewer is currently working (OSC 7501 = working)
	rev, _ := mc.SplitBlock(rex.SplitRequest{
		SessionID: ses.ID,
		WindowID:  win.ID,
		Label:     "@reviewer",
	})

	registry, err := state.Open(paths.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, block := range []rex.Block{lb, rev} {
		registry.Agents[block.ID] = &state.Agent{Block: block.ID, Session: ses.ID, Window: win.ID, Alias: block.Label, Phase: "ready"}
	}
	if err := registry.Save(); err != nil {
		t.Fatal(err)
	}
	registry.Close()
	mgr := &Manager{Client: mc, Paths: paths}

	// Send while reviewer is working -> MUST queue, NOT inject mid-turn
	res, err := mgr.Send(Message{
		FromBlock:   lead.ID,
		FromAlias:   "@architect",
		ToBlock:     rev.ID,
		ToAlias:     "@reviewer",
		Body:        "please review auth.go",
		ExpectReply: true,
	})
	if err != nil {
		t.Fatalf("Send failed: %v", err)
	}
	if res.Delivered {
		t.Fatalf("expected message to be queued while target is working")
	}
	if len(mc.Sent[rev.ID]) != 0 {
		t.Fatalf("message should not have been injected while working")
	}

	// Simulate OSC 7501 transition to done -> Lua hook calls Flush
	rb := mc.Blocks[rev.ID]
	rb.ProgramStatus = rex.StatusDone
	mc.Blocks[rev.ID] = rb

	flushed, err := mgr.Flush(rev.ID)
	if err != nil || flushed != 1 {
		t.Fatalf("Flush() = %d, err=%v; want 1", flushed, err)
	}
	if len(mc.Sent[rev.ID]) != 1 || !strings.Contains(mc.Sent[rev.ID][0], "please review auth.go") {
		t.Fatalf("unexpected injected message: %v", mc.Sent[rev.ID])
	}

	// Reviewer replies -> routed back to @architect (idle -> delivered immediately)
	repRes, err := mgr.Reply(res.Message.ID, rev.ID, "@reviewer", "LGTM with one mutex note")
	if err != nil {
		t.Fatalf("Reply failed: %v", err)
	}
	if !repRes.Delivered {
		t.Fatalf("expected immediate delivery to idle @architect")
	}
	if len(mc.Sent[lead.ID]) != 1 || !strings.Contains(mc.Sent[lead.ID][0], "LGTM with one mutex note") {
		t.Fatalf("unexpected reply delivered to lead: %v", mc.Sent[lead.ID])
	}
}

func TestSteerWhileWorkingAndQueueWhileBlocked(t *testing.T) {
	tmp := t.TempDir()
	paths := config.NewPaths(filepath.Join(tmp, "cfg"), filepath.Join(tmp, "state"))
	reg, err := config.LoadHarnessRegistry("", func(string) (string, error) { return "/bin/true", nil })
	if err != nil {
		t.Fatal(err)
	}
	mc := rex.NewMockClient()
	ses, _ := mc.CreateSession("proj:demo", tmp)
	win, lead, _ := mc.CreateWindow(ses.ID, "task:steer", tmp, nil, nil)
	_ = mc.SetBlockLabel(lead.ID, "@architect")
	lb := mc.Blocks[lead.ID]
	lb.ProgramStatus = rex.StatusWorking
	mc.Blocks[lead.ID] = lb

	oc, _ := mc.SplitBlock(rex.SplitRequest{SessionID: ses.ID, WindowID: win.ID, Label: "@helper"})
	oc.ProgramStatus = rex.StatusWorking
	mc.Blocks[oc.ID] = oc

	registry, err := state.Open(paths.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	registry.Agents[lead.ID] = &state.Agent{Block: lead.ID, Session: ses.ID, Window: win.ID, Alias: "@architect", Harness: "codex", Phase: "ready"}
	registry.Agents[oc.ID] = &state.Agent{Block: oc.ID, Session: ses.ID, Window: win.ID, Alias: "@helper", Harness: "opencode", Phase: "ready"}
	if err := registry.Save(); err != nil {
		registry.Close()
		t.Fatal(err)
	}
	registry.Close()

	mgr := &Manager{Client: mc, Paths: paths, Registry: reg}

	// 1. Default steer on codex while working delivers immediately (twice in a row without blocking on Awaiting).
	for i, body := range []string{"stop, wrong branch", "switch to main first"} {
		res, err := mgr.Send(Message{FromBlock: oc.ID, ToBlock: lead.ID, Body: body})
		if err != nil || !res.Delivered || !res.Steered {
			t.Fatalf("steer #%d failed: res=%+v err=%v", i+1, res, err)
		}
	}
	if len(mc.Sent[lead.ID]) != 2 {
		t.Fatalf("expected 2 steered messages, got %v", mc.Sent[lead.ID])
	}

	// 2. While blocked (approval prompt), even codex MUST queue.
	lb.ProgramStatus = rex.StatusBlocked
	mc.Blocks[lead.ID] = lb
	blockedRes, err := mgr.Send(Message{FromBlock: oc.ID, ToBlock: lead.ID, Body: "queued during approval"})
	if err != nil || blockedRes.Delivered || blockedRes.Steered || len(mc.Sent[lead.ID]) != 2 {
		t.Fatalf("expected queued while blocked, got res=%+v sent=%d err=%v", blockedRes, len(mc.Sent[lead.ID]), err)
	}

	// Transition blocked -> working immediately steers the queued message via Event.
	lb.ProgramStatus = rex.StatusWorking
	mc.Blocks[lead.ID] = lb
	n, err := mgr.Event(lead.ID, rex.StatusWorking)
	if err != nil || n != 1 || len(mc.Sent[lead.ID]) != 3 || !strings.Contains(mc.Sent[lead.ID][2], "queued during approval") {
		t.Fatalf("expected blocked->working to steer queued message, n=%d sent=%v err=%v", n, mc.Sent[lead.ID], err)
	}

	// 3. Explicit Mode="queue" on codex while working queues until done.
	qRes, err := mgr.Send(Message{FromBlock: oc.ID, ToBlock: lead.ID, Body: "after current turn", Mode: "queue"})
	if err != nil || qRes.Delivered || len(mc.Sent[lead.ID]) != 3 {
		t.Fatalf("expected explicit queue mode to hold message, got res=%+v err=%v", qRes, err)
	}
	// Drain while still working must NOT steer an explicit queue message.
	if pending, err := mgr.Drain(lead.ID); err != nil || !pending || len(mc.Sent[lead.ID]) != 3 {
		t.Fatalf("expected explicit queue message to remain pending, pending=%v err=%v", pending, err)
	}
	lb.ProgramStatus = rex.StatusDone
	mc.Blocks[lead.ID] = lb
	if n, err := mgr.Flush(lead.ID); err != nil || n != 1 || len(mc.Sent[lead.ID]) != 4 {
		t.Fatalf("expected flush on done to deliver queued message, n=%d err=%v", n, err)
	}

	// 4. Non-steer harness (opencode) queues by default while working, but explicit Mode="steer" overrides.
	ocDefault, err := mgr.Send(Message{FromBlock: lead.ID, ToBlock: oc.ID, Body: "normal opencode msg"})
	if err != nil || ocDefault.Delivered || len(mc.Sent[oc.ID]) != 0 {
		t.Fatalf("expected opencode default to queue while working, got %+v", ocDefault)
	}
	// Clear queued message via done first so explicit steer is head of queue.
	oc.ProgramStatus = rex.StatusDone
	mc.Blocks[oc.ID] = oc
	if _, err := mgr.Flush(oc.ID); err != nil {
		t.Fatal(err)
	}
	oc.ProgramStatus = rex.StatusWorking
	mc.Blocks[oc.ID] = oc
	ocSteer, err := mgr.Send(Message{FromBlock: lead.ID, ToBlock: oc.ID, Body: "urgent steer", Mode: "steer"})
	if err != nil || !ocSteer.Delivered || !ocSteer.Steered || len(mc.Sent[oc.ID]) != 2 {
		t.Fatalf("expected explicit Mode=steer to override opencode default, got res=%+v err=%v", ocSteer, err)
	}
}
