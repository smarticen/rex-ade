package mailbox

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
)

// probeTransport can change registry bindings or cancel a wait while a live
// lookup is in flight. It never starts a real Rex process.
type probeTransport struct {
	Transport
	probe func(string) (rex.Block, error)
}

func (p probeTransport) GetBlock(id string) (rex.Block, error) { return p.probe(id) }

func queuedAndIdle(t *testing.T) (*Manager, *rex.MockClient) {
	t.Helper()
	m, c := setupQueue(t)
	r, err := m.Send(Message{ID: "queued", ToBlock: "worker", Body: "one", Mode: "queue"})
	if err != nil || r.Reason != "queued" {
		t.Fatal(r, err)
	}
	b := c.Blocks["worker"]
	b.ProgramStatus = rex.StatusIdle
	c.Blocks["worker"] = b
	return m, c
}

func TestWatchCancellationBeforeClaim(t *testing.T) {
	m, c := queuedAndIdle(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	m.Client = probeTransport{c, func(id string) (rex.Block, error) {
		cancel()
		return c.GetBlock(id)
	}}
	if err := m.Watch(ctx, time.Millisecond); err != nil {
		t.Fatal(err)
	}
	reg, err := state.Snapshot(m.Paths.StateDir)
	if err != nil || len(c.Sent) != 0 || reg.Messages[0].Status != "queued" {
		t.Fatal("cancelled probe submitted or claimed the message", err)
	}
}

func TestWatchIsolatesDisappearedPaneAcrossPolls(t *testing.T) {
	m, c := queuedAndIdle(t)
	if err := state.Update(m.Paths.StateDir, func(reg *state.Registry) error {
		reg.Agents["absent"] = &state.Agent{Block: "absent", Window: "window", Session: "session", Alias: "@old"}
		reg.Messages = append(reg.Messages, Message{ID: "missing", ToBlock: "absent", Status: "queued", Body: "other"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	// "absent" sorts first. The healthy pane needs a second poll.
	client := &sequenceClient{MockClient: c, pasted: cancel, states: []rex.ProgramStatus{
		rex.StatusUnknown, rex.StatusBlocked, rex.StatusUnknown, rex.StatusIdle,
	}}
	m.Client = client
	err := m.Watch(ctx, time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "missing") || client.probes != 4 || len(c.Sent["worker"]) != 1 {
		t.Fatal("one missing pane starved a healthy queue or hid the error", err, client.probes, c.Sent)
	}
}

func TestWatchForgetsRecoveredProbeError(t *testing.T) {
	m, c := queuedAndIdle(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	attempts := 0
	m.Client = probeTransport{&sequenceClient{MockClient: c, pasted: cancel}, func(id string) (rex.Block, error) {
		attempts++
		if attempts == 1 {
			return rex.Block{}, errors.New("transient outage")
		}
		return c.GetBlock(id)
	}}
	if err := m.Watch(ctx, time.Millisecond); err != nil || attempts != 2 || len(c.Sent["worker"]) != 1 {
		t.Fatal("transient error outlived its successful retry", err, attempts, c.Sent)
	}
}

func TestClaimRechecksTaskAfterProbe(t *testing.T) {
	m, c := queuedAndIdle(t)
	if err := state.Update(m.Paths.StateDir, func(reg *state.Registry) error {
		reg.Agents["worker"].TaskID = "before"
		reg.Messages[0].TaskID = "before"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	m.Client = probeTransport{c, func(id string) (rex.Block, error) {
		if err := state.Update(m.Paths.StateDir, func(reg *state.Registry) error {
			reg.Agents[id].TaskID = "after"
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return c.GetBlock(id)
	}}
	if n, err := m.Flush("worker"); err == nil || n != 0 || len(c.Sent) != 0 {
		t.Fatal("task changed during live probe", n, err, c.Sent)
	}
}
