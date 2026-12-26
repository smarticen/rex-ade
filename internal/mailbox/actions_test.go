package mailbox

import (
	"strings"
	"testing"
	"time"

	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
)

type immediateReply struct{ *rex.MockClient }

func (c immediateReply) SubmitText(id, text string) (time.Time, error) {
	// Simulate a TUI that processes Enter and sends its next OSC 7501
	// update before the CLI process exits. Use a fixed clock, no sleeps.
	b := c.Blocks[id]
	before := b.StatusTime.Add(time.Second)
	b.StatusTime = before.Add(time.Millisecond)
	b.ProgramStatus = rex.StatusDone
	c.Blocks[id] = b
	return before, c.MockClient.SendText(id, text, true)
}

func TestQuickReplyBetweenEnterAndCommit(t *testing.T) {
	m, c := setupQueue(t)
	b := c.Blocks["worker"]
	b.ProgramStatus = rex.StatusIdle
	b.StatusTime = time.Unix(100, 0)
	c.Blocks[b.ID] = b
	m.Client = immediateReply{c}
	for _, body := range []string{"first", "second", "third"} {
		r, err := m.Send(Message{ToBlock: b.ID, Body: body})
		if err != nil || !r.Delivered {
			t.Fatal(r, err)
		}
	}
	if len(c.Sent[b.ID]) != 3 {
		t.Fatal(c.Sent)
	}
}

type skewedClock struct{ *rex.MockClient }

func (c skewedClock) SubmitText(id, text string) (time.Time, error) {
	return time.Unix(99, 0), c.MockClient.SendText(id, text, true)
}

func TestSameIdleSnapshotCannotBeReusedAfterClockRollback(t *testing.T) {
	m, c := setupQueue(t)
	b := c.Blocks["worker"]
	b.ProgramStatus, b.StatusTime = rex.StatusIdle, time.Unix(100, 100)
	c.Blocks[b.ID] = b
	m.Client = skewedClock{c}
	for _, body := range []string{"one", "two"} {
		if _, err := m.Send(Message{ToBlock: b.ID, Body: body}); err != nil {
			t.Fatal(err)
		}
	}
	if len(c.Sent[b.ID]) != 1 {
		t.Fatalf("reused the same idle observation: %v", c.Sent)
	}
	b.StatusTime = b.StatusTime.Add(time.Nanosecond)
	c.Blocks[b.ID] = b
	if n, err := m.Flush(b.ID); err != nil || n != 1 || len(c.Sent[b.ID]) != 2 {
		t.Fatal("lost a fresh status within the same millisecond", n, err, c.Sent)
	}
}

func TestManualResolutionCannotRaceEnter(t *testing.T) {
	m, c := setupQueue(t)
	m.Client = &sequenceClient{MockClient: c, states: []rex.ProgramStatus{rex.StatusIdle}, pasted: func() {
		if err := m.Resolve("busy", "cancelled"); err == nil || !strings.Contains(err.Error(), "in progress") {
			t.Fatal(err)
		}
		if msg, err := m.Receive("worker"); err == nil || msg.ID != "" {
			t.Fatal(msg, err)
		}
		if err := m.FinishTurn("worker", "ready", ""); err == nil || !strings.Contains(err.Error(), "in progress") {
			t.Fatal("a concurrent ready could be overwritten by submission", err)
		}
	}}
	r, err := m.Send(Message{ID: "busy", ToBlock: "worker", Body: "one"})
	if err != nil || !r.Delivered || len(c.Sent["worker"]) != 1 {
		t.Fatal(r, err, c.Sent)
	}
	if err := m.Resolve("busy", "cancelled"); err == nil {
		t.Fatal("cancelled submitted message")
	}
	if err := m.FinishTurn("worker", "ready", ""); err != nil {
		t.Fatal(err)
	}
	reg, err := state.Snapshot(m.Paths.StateDir)
	if err != nil || reg.Agents["worker"].Awaiting {
		t.Fatal("ready after submission must clear the barrier", err)
	}
}

func TestConflictingTaskCannotClaimPersistedMessage(t *testing.T) {
	m, c := setupQueue(t)
	if err := state.Update(m.Paths.StateDir, func(reg *state.Registry) error {
		reg.Agents["worker"].TaskID = "current"
		reg.Agents["peer"] = &state.Agent{Block: "peer", Session: "session", Window: "window", Alias: "@lead", TaskID: "current"}
		reg.Messages = []Message{
			{ID: "earlier", FromBlock: "peer", ToBlock: "worker", TaskID: "earlier", Body: "other", Status: "submitted"},
			{ID: "old", ToBlock: "worker", TaskID: "earlier", Body: "old text", Status: "queued"},
			{ID: "legacy", ToBlock: "worker", Body: "legacy text", Status: "queued"},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if n, err := m.Flush("worker"); err == nil || n != 0 || len(c.Sent) != 0 {
		t.Fatal("misrouted queued message", n, err)
	}
	if _, err := m.Send(Message{ID: "old", ToBlock: "worker", Body: "old text"}); err == nil {
		t.Fatal("reused another task's idempotency key")
	}
	if _, err := m.Reply("earlier", "worker", "@dev", "reply"); err == nil {
		t.Fatal("replied to another task's message")
	}
	if got, err := m.Receive("worker"); err == nil || got.ID != "" {
		t.Fatal("read another task's message", got, err)
	}
	if _, history, err := m.Room("worker"); err != nil || len(history) != 1 || history[0].ID != "legacy" {
		t.Fatal("incorrect history", history, err)
	}
	if err := m.Resolve("old", "cancelled"); err != nil {
		t.Fatal(err)
	}
	if got, err := m.Receive("worker"); err != nil || got.ID != "legacy" {
		t.Fatal("pre-task-ID message should remain readable", got, err)
	}
}

func TestManualActionsHonorQueueAndOwnership(t *testing.T) {
	m, c := setupQueue(t)
	msg := Message{ID: "job", ToBlock: "worker", Body: "go"}
	if _, err := m.Send(msg); err != nil {
		t.Fatal(err)
	}
	if err := m.Resolve("job", "submitted"); err == nil {
		t.Fatal("claimed an undelivered message")
	}
	if got, err := m.Receive("worker"); err != nil || got.ID != "job" || got.Status != "submitted" {
		t.Fatal(got, err)
	}
	if again, err := m.Receive("worker"); err != nil || again.ID != "" {
		t.Fatal(again, err)
	}
	if _, err := m.Receive("other"); err == nil {
		t.Fatal("unknown pane")
	}
	if err := m.FinishTurn("other", "completed", ""); err == nil {
		t.Fatal("unknown pane")
	}
	if err := m.FinishTurn("worker", "completed", "done"); err != nil {
		t.Fatal(err)
	}
	msg.ID = "cancel"
	if _, err := m.Send(msg); err != nil {
		t.Fatal(err)
	}
	if err := m.Resolve("cancel", "cancelled"); err != nil {
		t.Fatal(err)
	}
	reg, err := state.Snapshot(m.Paths.StateDir)
	if err != nil || len(reg.Results) != 1 || reg.Pending("worker") != nil || len(c.Sent) != 0 {
		t.Fatal(reg, err)
	}
}

func TestExplicitResolutionReleasesCrashBarrier(t *testing.T) {
	m, _ := setupQueue(t)
	if err := state.Update(m.Paths.StateDir, func(reg *state.Registry) error {
		reg.Messages = append(reg.Messages, Message{ID: "stale", ToBlock: "worker", Status: "uncertain"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := m.Resolve("stale", "submitted"); err != nil {
		t.Fatal(err)
	}
	reg, err := state.Snapshot(m.Paths.StateDir)
	if err != nil || reg.Pending("worker") != nil || !reg.Agents["worker"].Awaiting {
		t.Fatal(reg, err)
	}
	if err := m.FinishTurn("worker", "ready", ""); err != nil {
		t.Fatal(err)
	}
	reg, _ = state.Snapshot(m.Paths.StateDir)
	if reg.Agents["worker"].Awaiting {
		t.Fatal("ready did not clear barrier")
	}
}
