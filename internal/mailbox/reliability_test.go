package mailbox

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
)

func setupQueue(testingContext *testing.T) (*Manager, *rex.MockClient) {
	testingContext.Helper()
	root := testingContext.TempDir()
	paths := config.NewPaths(root, root)
	client := rex.NewMockClient()
	client.Blocks["worker"] = rex.Block{ID: "worker", WindowID: "window", SessionID: "session", Label: "@dev", ProgramStatus: rex.StatusWorking}
	registry, err := state.Open(root)
	if err != nil {
		testingContext.Fatal(err)
	}
	defer registry.Close()
	registry.Agents["worker"] = &state.Agent{Block: "worker", Session: "session", Window: "window", Alias: "@dev"}
	if err := registry.Save(); err != nil {
		testingContext.Fatal(err)
	}
	return &Manager{Client: client, Paths: paths}, client
}
func TestFIFOAndConcurrentFlush(testingContext *testing.T) {
	manager, client := setupQueue(testingContext)
	first := Message{ID: "first", ToBlock: "worker", Body: "one"}
	if _, err := manager.Send(first); err != nil {
		testingContext.Fatal(err)
	}
	if _, err := manager.Send(first); err != nil {
		testingContext.Fatal(err)
	}
	block := client.Blocks["worker"]
	block.ProgramStatus = rex.StatusIdle
	client.Blocks["worker"] = block
	second, err := manager.Send(Message{ToBlock: "worker", Body: "two"})
	if err != nil || second.Delivered || len(client.Sent["worker"]) != 1 || !strings.Contains(client.Sent["worker"][0], "one") {
		testingContext.Fatalf("wrong order %v %v", second, err)
	}
	block.ProgramStatus = rex.StatusWorking
	client.Blocks["worker"] = block
	if _, err := manager.Flush("worker"); err != nil {
		testingContext.Fatal(err)
	}
	block.ProgramStatus = rex.StatusDone
	client.Blocks["worker"] = block
	var group sync.WaitGroup
	for range 12 {
		group.Go(func() {
			if _, err := manager.Flush("worker"); err != nil {
				testingContext.Error(err)
			}
		})
	}
	group.Wait()
	if len(client.Sent["worker"]) != 2 {
		testingContext.Fatal(client.Sent)
	}
}

type interrupted struct{ *rex.MockClient }

func (client interrupted) SendText(id, body string, submit bool) error {
	client.MockClient.SendText(id, body, submit)
	return errors.New("lost response")
}
func TestUncertainNeverReplays(testingContext *testing.T) {
	manager, client := setupQueue(testingContext)
	block := client.Blocks["worker"]
	block.ProgramStatus = rex.StatusIdle
	client.Blocks["worker"] = block
	manager.Client = interrupted{client}
	result, err := manager.Send(Message{ToBlock: "worker", Body: "once"})
	if err == nil || result.Reason != "uncertain" {
		testingContext.Fatal(result, err)
	}
	reopened := Manager{Paths: manager.Paths, Client: client}
	if count, err := reopened.Flush("worker"); err != nil || count != 0 || len(client.Sent["worker"]) != 1 {
		testingContext.Fatal(count, err)
	}
}
func TestUnmanagedOrMovedPane(testingContext *testing.T) {
	manager, client := setupQueue(testingContext)
	block := client.Blocks["worker"]
	block.WindowID = "other"
	block.ProgramStatus = rex.StatusIdle
	client.Blocks["worker"] = block
	if _, err := manager.ResolveAlias("session", "window", "@dev"); err == nil {
		testingContext.Fatal("moved pane matched")
	}
	if _, err := manager.Send(Message{ToBlock: "user", Body: "no"}); err == nil {
		testingContext.Fatal("unmanaged send")
	}
	if _, err := manager.Send(Message{ToBlock: "worker", Body: "no"}); err != nil || len(client.Sent) != 0 {
		testingContext.Fatal(err, client.Sent)
	}
}

func TestNewTurnUnblocksDelivery(testingContext *testing.T) {
	manager, client := setupQueue(testingContext)
	block := client.Blocks["worker"]
	block.ProgramStatus = rex.StatusIdle
	block.StatusTime = time.Now().Add(-time.Minute)
	client.Blocks[block.ID] = block
	for _, body := range []string{"one", "two"} {
		if _, err := manager.Send(Message{ToBlock: block.ID, Body: body}); err != nil {
			testingContext.Fatal(err)
		}
	}
	if len(client.Sent[block.ID]) != 1 {
		testingContext.Fatal("same status reused")
	}
	block.StatusTime = time.Now().Add(time.Minute)
	client.Blocks[block.ID] = block
	if pending, err := manager.Drain(block.ID); err != nil || pending || len(client.Sent[block.ID]) != 2 {
		testingContext.Fatal(pending, err)
	}
}

func TestLegacySlugMessageSurvivesUpgrade(t *testing.T) {
	m, c := setupQueue(t)
	if err := state.Update(m.Paths.StateDir, func(reg *state.Registry) error {
		a := reg.Agents["worker"]
		a.Lead, a.Task = true, "demo"
		reg.Messages = []Message{{
			ID: "legacy", ToBlock: a.Block, ToAlias: a.Alias, FromAlias: "user",
			TaskID: a.Task, Status: "queued", Body: "before upgrade",
		}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	b := c.Blocks["worker"]
	b.ProgramStatus = rex.StatusIdle
	c.Blocks[b.ID] = b
	if n, err := m.Flush(b.ID); err != nil || n != 1 {
		t.Fatalf("old queue not delivered: %d, %v", n, err)
	}
	if n, err := m.Flush(b.ID); err != nil || n != 0 || len(c.Sent[b.ID]) != 1 {
		t.Fatalf("replayed on reopen: %d, %v, %v", n, err, c.Sent)
	}
}
