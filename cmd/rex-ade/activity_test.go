package main

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
)

func TestActivityViewScopesByTaskAcrossRestores(t *testing.T) {
	current := state.Agent{Block: "lead", Task: "feature", TaskID: "feature-2", Project: "p", Session: "s", Window: "w"}
	previous, foreign, legacy := current, current, current
	previous.Block, previous.Window, previous.Released, previous.Result = "old", "before", true, "previous result"
	foreign.Block, foreign.TaskID, foreign.Window, foreign.Result = "other", "feature", "elsewhere", "foreign result"
	legacy.Block, legacy.TaskID, legacy.Task, legacy.Result = "legacy", "", current.TaskID, "legacy result"
	unknown := legacy
	unknown.Window, unknown.Result = "elsewhere", "unknown result"
	reg := &state.Registry{
		Agents:  map[string]*state.Agent{"lead": &current, "old": &previous, "other": &foreign, "legacy": &legacy},
		Results: []state.Agent{previous, foreign, legacy, unknown},
		Messages: []state.Message{
			{TaskID: current.TaskID, ToBlock: "old", Body: "previous queue", Status: "uncertain"},
			{TaskID: foreign.TaskID, ToBlock: "lead", Body: "foreign queue", Status: "queued"},
			{ToBlock: "legacy", Body: "legacy queue", Status: "queued"},
			{ToBlock: "missing", Body: "unknown queue", Status: "queued"},
			{TaskID: current.TaskID, Body: "already sent", Status: "submitted"},
			{TaskID: current.TaskID, Body: "cancelled", Status: "cancelled"},
		},
	}
	for _, cmd := range []string{"history", "inbox"} {
		for _, block := range []string{"lead", "", "shell"} {
			var buf bytes.Buffer
			if err := writeActivity(json.NewEncoder(&buf), reg, block, cmd); err != nil {
				t.Fatal(err)
			}
			text := buf.String()
			if !strings.Contains(text, "previous ") || !strings.Contains(text, "legacy ") ||
				strings.Contains(text, "foreign ") != (block != "lead") || strings.Contains(text, "unknown ") != (block != "lead") ||
				strings.Contains(text, "already sent") || strings.Contains(text, "cancelled") {
				t.Fatalf("wrong %s view for %q: %s", cmd, block, text)
			}
		}
	}
}

type statusClient struct {
	*rex.MockClient
	reads []string
}

func (c *statusClient) GetBlock(id string) (rex.Block, error) {
	c.reads = append(c.reads, id)
	return c.MockClient.GetBlock(id)
}

func TestStatusOnlyProbesSelectedTask(t *testing.T) {
	c := &statusClient{MockClient: rex.NewMockClient()}
	reg := &state.Registry{Agents: map[string]*state.Agent{}}
	for _, id := range []string{"lead", "coder", "elsewhere", "stale", "released"} {
		a := &state.Agent{Task: "same", TaskID: "here", Session: "s", Window: "w", Block: id, Alias: "@coder", Released: id == "released", Lead: id == "lead"}
		switch id {
		case "lead":
			a.Alias = "@lead"
		case "elsewhere":
			a.Window, a.TaskID = "w2", "other"
		case "stale":
			a.TaskID = "before"
		}
		reg.Agents[id] = a
		c.Blocks[id] = rex.Block{ID: id, Label: a.Alias, SessionID: a.Session, WindowID: a.Window, ProgramStatus: rex.StatusIdle}
	}
	reg.Messages = []state.Message{{ToBlock: "lead", TaskID: "other", Status: "queued"}, {ToBlock: "coder", TaskID: "here", Status: "uncertain"}}
	rows := collectStatus(c, reg, currentMember(reg, "lead"), "", "")
	slices.Sort(c.reads)
	if !slices.Equal(c.reads, []string{"coder", "lead"}) || len(rows) != 2 || !rows[0].Lead || rows[0].Pending || rows[1].Status != rex.StatusIdle || !rows[1].Pending {
		t.Fatal(c.reads, rows)
	}
	if rows := collectStatus(c, reg, nil, "s", "w"); len(rows) != 3 || rows[0].Pending {
		t.Fatal("native status counted an old queue against the current pane", rows)
	}
	if rows := collectStatus(c, reg, nil, "s", "w2"); len(rows) != 1 || rows[0].Block != "elsewhere" {
		t.Fatal(rows)
	}
}
