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
