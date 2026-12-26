package mailbox

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
)

type sequenceClient struct {
	*rex.MockClient
	states []rex.ProgramStatus
	probes int
	pasted func()
}

func (c *sequenceClient) GetBlock(id string) (rex.Block, error) {
	b, err := c.MockClient.GetBlock(id)
	if c.probes < len(c.states) {
		b.ProgramStatus = c.states[c.probes]
	}
	c.probes++
	return b, err
}
func (c *sequenceClient) SendText(id, body string, submit bool) error {
	if c.pasted != nil {
		c.pasted()
	}
	return c.MockClient.SendText(id, body, submit)
}

func TestSenderChecksLiveStateUntilReady(t *testing.T) {
	m, client := setupQueue(t)
	seq := &sequenceClient{MockClient: client, states: []rex.ProgramStatus{
		rex.StatusBlocked, rex.StatusUnknown, rex.StatusWorking, rex.StatusDone,
	}}
	m.Client = seq
	m.Wait = time.Second
	m.pollInterval = time.Millisecond
	r, err := m.Send(Message{ToBlock: "worker", Body: "deliver once", Mode: "queue"})
	if err != nil || !r.Delivered || r.Steered || seq.probes != 4 || len(client.Sent["worker"]) != 1 {
		t.Fatal(r, err, seq.probes, client.Sent)
	}
}

func TestSenderTimesOutWithoutLosingQueue(t *testing.T) {
	m, client := setupQueue(t)
	m.Wait = 10 * time.Millisecond
	m.pollInterval = 2 * time.Millisecond
	msg := Message{ID: "test", ToBlock: "worker", Body: "later"}
	r, err := m.Send(msg)
	if err != nil || r.Reason != "queued" || len(client.Sent) > 0 {
		t.Fatal(r, err)
	}
	if r, err = m.Send(msg); err != nil || r.Reason != "queued" {
		t.Fatal(r, err)
	}
	msg.Mode = "steer"
	if _, err = m.Send(msg); err == nil {
		t.Fatal("mode conflict accepted")
	}
	snap, err := state.Snapshot(m.Paths.StateDir)
	if err != nil || len(snap.Messages) != 1 {
		t.Fatal(snap, err)
	}
}

func TestWatchOnlyInspectsQueuedManagedPanes(t *testing.T) {
	m, client := setupQueue(t)
	if _, err := m.Send(Message{ToBlock: "worker", Body: "wake"}); err != nil {
		t.Fatal(err)
	}
	if err := state.Update(m.Paths.StateDir, func(reg *state.Registry) error {
		for _, id := range []string{"ambiguous", "closed", "other"} {
			reg.Agents[id] = &state.Agent{Block: id, Window: "win", Session: "ses", Alias: "@" + id, Released: id == "closed"}
		}
		reg.Messages = append(reg.Messages, Message{ToBlock: "ambiguous", Status: "uncertain"}, Message{ToBlock: "ambiguous", Status: "queued"}, Message{ToBlock: "closed", Status: "queued"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	seq := &sequenceClient{MockClient: client, states: []rex.ProgramStatus{rex.StatusBlocked, rex.StatusIdle}, pasted: cancel}
	m.Client = seq
	if err := m.Watch(ctx, time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if seq.probes != 2 || len(client.Sent["worker"]) != 1 {
		t.Fatal(seq.probes, client.Sent)
	}
	// The watcher was cancelled during submission. The result must still
	// be committed, so a later watch cannot submit the same text twice.
	snap, err := state.Snapshot(m.Paths.StateDir)
	if err != nil || snap.Pending("worker") != nil || !snap.Agents["worker"].Awaiting {
		t.Fatal("cancelled watch lost the submission result", err)
	}
	if err := m.Watch(ctx, 0); err == nil {
		t.Fatal("zero interval accepted")
	}
}

func TestDeliveryReleasesWriterLockAndClaimsOnce(t *testing.T) {
	m, client := setupQueue(t)
	started, finish := make(chan struct{}), make(chan struct{})
	var once sync.Once
	m.Client = &sequenceClient{MockClient: client, states: []rex.ProgramStatus{rex.StatusIdle}, pasted: func() {
		once.Do(func() { close(started) })
		<-finish
	}}
	done := make(chan error, 1)
	go func() { _, err := m.Send(Message{ToBlock: "worker", Body: "slow send"}); done <- err }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		close(finish)
		t.Fatal("send did not start")
	}
	writer := make(chan error, 1)
	go func() {
		err := state.Update(m.Paths.StateDir, func(reg *state.Registry) error {
			if head := reg.Pending("worker"); head == nil || head.Status != "uncertain" {
				return errors.New("no durable barrier")
			}
			reg.Sessions["other"] = "independent"
			return nil
		})
		if err == nil {
			if n, flushErr := m.Flush("worker"); flushErr != nil || n != 0 {
				err = errors.New("concurrent replay")
			}
		}
		writer <- err
	}()
	select {
	case err := <-writer:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(time.Second):
		t.Error("registry locked across terminal I/O")
	}
	close(finish)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	reg, err := state.Snapshot(m.Paths.StateDir)
	if err != nil || reg.Sessions["other"] != "independent" || len(client.Sent["worker"]) != 1 {
		t.Fatal(reg, err)
	}
}

func TestBroadcastReportsEachCommittedOutcome(t *testing.T) {
	m, client := setupQueue(t)
	if err := state.Update(m.Paths.StateDir, func(reg *state.Registry) error {
		reg.Agents["worker"].Lifecycle = "teammate"
		for _, id := range []string{"lead", "qa"} {
			reg.Agents[id] = &state.Agent{Block: id, Alias: "@" + id, Window: "window", Session: "session", Lifecycle: "teammate"}
			client.Blocks[id] = rex.Block{ID: id, WindowID: "window", SessionID: "session", Label: "@" + id, ProgramStatus: rex.StatusIdle}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	results, err := m.Broadcast("lead", "review together", "queue")
	if err != nil || len(results) != 2 {
		t.Fatalf("recipients: %+v, %v", results, err)
	}
	if results[0].ToAlias != "@dev" || results[0].Status != "queued" || results[1].ToAlias != "@qa" || results[1].Status != "submitted" || results[0].Group != results[1].Group {
		t.Fatalf("results disagree with delivery: %+v", results)
	}
	if len(client.Sent["worker"]) != 0 || len(client.Sent["qa"]) != 1 {
		t.Fatal(client.Sent)
	}
	_, history, err := m.Room("lead")
	if err != nil || len(history) != 1 || history[0].ToAlias != "@all" {
		t.Fatal(history, err)
	}
}

func TestSenderStopsAfterOwnMessageWasReceived(t *testing.T) {
	m, client := setupQueue(t)
	b := client.Blocks["worker"]
	b.ProgramStatus = rex.StatusIdle
	client.Blocks[b.ID] = b
	m.Wait, m.pollInterval = time.Second, time.Millisecond
	probes := 0
	m.Client = probeTransport{interrupted{client}, func(id string) (rex.Block, error) {
		probes++
		if probes == 1 {
			// The first sender holds the recipient lock while reading Rex.
			// A second sender queues B, then receive consumes A locally.
			other := *m
			other.Wait = 0
			if r, err := other.Send(Message{ID: "B", ToBlock: id, Body: "second"}); err != nil || r.Reason != "queued" {
				t.Fatal(r, err)
			}
			if got, err := m.Receive(id); err != nil || got.ID != "A" {
				t.Fatal(got, err)
			}
		}
		return client.GetBlock(id)
	}}
	r, err := m.Send(Message{ID: "A", ToBlock: b.ID, Body: "first"})
	if err != nil || !r.Delivered || probes != 1 || len(client.Sent[b.ID]) != 0 {
		t.Fatal("sender of A advanced B", r, err, probes, client.Sent)
	}
	m.Client = client
	if n, err := m.Flush(b.ID); err != nil || n != 1 || len(client.Sent[b.ID]) != 1 {
		t.Fatal("B should still be ready to flush", n, err, client.Sent)
	}
}

func TestSenderAdvancesEarlierEntriesInOrder(t *testing.T) {
	m, client := queuedAndIdle(t)
	b := client.Blocks["worker"]
	b.StatusTime = time.Unix(100, 0)
	client.Blocks[b.ID] = b
	m.Client = immediateReply{client}
	m.Wait, m.pollInterval = time.Second, time.Millisecond
	r, err := m.Send(Message{ID: "next", ToBlock: b.ID, Body: "two"})
	sent := client.Sent[b.ID]
	if err != nil || !r.Delivered || len(sent) != 2 || sent[0] != "[rex-ade msg=queued from=user] one" || sent[1] != "[rex-ade msg=next from=user] two" {
		t.Fatal("sender skipped the earlier entry", r, err, sent)
	}
}
