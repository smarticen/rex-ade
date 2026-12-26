package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/display"
	"github.com/smarticen/rex-ade/internal/layout"
	"github.com/smarticen/rex-ade/internal/mailbox"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/team"
	"github.com/smarticen/rex-ade/internal/terminal"
	"github.com/smarticen/rex-ade/internal/tui"
)

// Color may change emphasis only. Every state, command and ID must survive
// NO_COLOR, and data supplied by a repository must never control the terminal.
func renderCLI(t *testing.T, width int, render func(*console)) string {
	t.Helper()
	var plain, styled bytes.Buffer
	render(&console{out: &plain, width: width})
	render(&console{out: &styled, width: width, color: true})
	got := plain.String()
	if strings.Contains(styled.String(), "\x1b[48;") || strings.Contains(got, " ADE ") || strings.ContainsAny(got, "├╰─│▏") {
		t.Fatalf("report drew a panel in scrollback:\n%s", got)
	}
	if got != terminal.StripANSI(styled.String()) || strings.ContainsAny(got, "\x1b\r\t\u202e") || !utf8.ValidString(got) {
		t.Fatalf("color changed the data or emitted controls at %d cells:\n%q\n%q", width, got, styled.String())
	}
	return got
}

func TestHelpReflectsRegisteredFlags(t *testing.T) {
	fs := flag.NewFlagSet("send", flag.ContinueOnError)
	fs.Bool("expect-reply", false, "include the reply command")
	fs.Duration("wait", 90*time.Second, "retry budget")
	fs.String("id", "", "idempotency key")
	fs.String("status", "", "filter by status (active|closed|archived)")
	for _, width := range []int{24, 40, 60, 80, 120} {
		text := renderCLI(t, width, func(c *console) { c.usage(); c.flagHelp(fs) })
		for _, name := range []string{"manage", "resume", "send", "resolve", "doctor", "--expect-reply", "--wait DURATION", "--id STRING", "1m30s"} {
			if !strings.Contains(text, name) {
				t.Errorf("%d: missing %s in %q", width, name, text)
			}
		}
		for _, line := range strings.Split(text, "\n") {
			if terminal.Width(line) > width {
				t.Errorf("%d cells overflowed: %q", width, line)
			}
		}
	}
}

func TestTTYTaskListUsesUnambiguousKeysAndCells(t *testing.T) {
	at := time.Date(2024, 4, 12, 9, 16, 0, 0, time.Local)
	tasks := []*state.Task{
		{ID: "window-12345678-1234-40fd-ad1f-d606d06a6386", Root: "/repo/工作台", Status: "closed", CreatedAt: at, UpdatedAt: at.AddDate(0, 0, 1), Panes: []state.TaskPane{{Lead: true, Harness: "codex", AgentSessionID: "chat"}, {Closed: true, AgentSessionID: "other"}}},
		{ID: "window-12345678-5678-40fd-ad1f-d606d06a6387", Root: "/repo/工作台", WorkDir: "/dev/review", Status: "active", UpdatedAt: at.Add(time.Hour)},
		{ID: "new", Name: "开发与👩‍💻集成\x1b[2J", Root: "/repo/服务", Status: "closed"},
	}
	for _, width := range []int{24, 30, 46, 80} {
		text := renderCLI(t, width, func(c *console) { c.tasks(tasks, tasks, tui.RestoreOptions{}) })
		if !strings.Contains(text, "window-12345678-1234") || !strings.Contains(text, "window-12345678-5678") ||
			strings.Contains(text, tasks[0].ID) || strings.Count(text, "工作台") != 1 || strings.Contains(text, "1/1") {
			t.Fatalf("ambiguous or repeated labels:\n%s", text)
		}
		if !strings.Contains(text, "  Codex") || !strings.Contains(text, "  review") || strings.Contains(text, "STATE") || strings.Contains(text, "LINKED") {
			t.Fatalf("missing task context or redundant columns:\n%s", text)
		}
		if !strings.Contains(text, "09:16") || !strings.Contains(text, "10:16") {
			t.Fatalf("automatic windows lack creation/update times:\n%s", text)
		}
		stateColumn := -1
		for _, line := range strings.Split(text, "\n") {
			if terminal.Width(line) > width {
				t.Fatalf("overflow %q", line)
			}
			for _, value := range []string{"active", "closed"} {
				if left, _, ok := strings.Cut(line, value); ok {
					if stateColumn < 0 {
						stateColumn = terminal.Width(left)
					}
					if stateColumn != terminal.Width(left) {
						t.Fatalf("uneven cells:\n%s", text)
					}
				}
			}
		}
	}
	for _, tc := range []struct {
		restore tui.RestoreOptions
		want    string
	}{{tui.RestoreOptions{AllPanes: true}, "2/2"}, {tui.RestoreOptions{Fresh: true}, "fresh"}} {
		text := renderCLI(t, 80, func(c *console) { c.tasks(tasks[:1], tasks, tc.restore) })
		if !strings.Contains(text, "window-12345678-1234") || !strings.Contains(text, tc.want) || strings.Contains(text, "5678-5678") {
			t.Fatal("filtered selector or restore plan changed", text)
		}
	}
}

func TestTTYTaskListFallsBackToShortSelector(t *testing.T) {
	tasks := []*state.Task{
		{ID: "window-99999999-1234-40fd-ad1f-d606d06a6386", Name: "A long and descriptive title", Root: "/dev/app", Status: "closed"},
		{ID: "window-77777777-1234-40fd-ad1f-d606d06a6387", UpdatedAt: time.Date(2024, 4, 12, 15, 29, 0, 0, time.Local), Root: "/dev/app", Status: "active"},
	}
	text := renderCLI(t, 24, func(c *console) { c.tasks(tasks, tasks, tui.RestoreOptions{}) })
	for _, task := range tasks {
		if strings.Contains(text, task.ID) || !strings.Contains(text, task.ID[:15]) {
			t.Fatalf("missing usable short selector:\n%s", text)
		}
	}
	text = renderCLI(t, 80, func(c *console) { c.tasks(tasks, tasks, tui.RestoreOptions{}) })
	if strings.Contains(text, "UPDATED") || strings.Count(text, "15:29") != 1 || !strings.Contains(text, tasks[0].Name) {
		t.Fatalf("duplicated fallback timestamp or missing title:\n%s", text)
	}
}

func TestTTYProjectGroupsKeepOrderAndDistinctRoots(t *testing.T) {
	tasks := []*state.Task{
		{ID: "checkout", Root: "/dev/engine", Status: "active"},
		{ID: "reports", Root: "/ops/engine", Status: "closed"},
		{ID: "signup", Root: "/dev/engine/.", Status: "closed"},
		{ID: "window-bb9b5589", Project: "tools", Status: "closed", Panes: []state.TaskPane{{Lead: true, Alias: "@builder"}}},
	}
	text := renderCLI(t, 80, func(c *console) { c.tasks(tasks, tasks, tui.RestoreOptions{}) })
	if strings.Count(text, "engine") != 2 || strings.Count(text, "tools") != 1 {
		t.Fatalf("missing or repeated project headers:\n%s", text)
	}
	tail := text
	for _, want := range []string{"engine  dev", "\n  checkout", "\n  signup", "\n\nengine  ops", "\n  reports", "\n\ntools", "\n  @builder", tasks[3].ID} {
		var found bool
		if _, tail, found = strings.Cut(tail, want); !found {
			t.Fatalf("missing or out-of-order %q:\n%s", want, text)
		}
	}
}

func TestTTYSameTaskTitlesKeepKeyAndActivityTime(t *testing.T) {
	at := time.Date(2024, 4, 9, 12, 27, 0, 0, time.Local)
	tasks := []*state.Task{
		{ID: "review", Name: "Review", Root: "/dev/app", Status: "closed", ClosedAt: at, UpdatedAt: at.Add(time.Hour), Panes: []state.TaskPane{{Lead: true, AgentSessionID: "lead"}, {Alias: "@editor"}}},
		{ID: "review-2", Name: "Review", Root: "/dev/app", Status: "active", UpdatedAt: at.Add(2 * time.Hour)},
	}
	for _, width := range []int{24, 45, 80} {
		text := renderCLI(t, width, func(c *console) { c.tasks(tasks, tasks, tui.RestoreOptions{}) })
		for _, want := range []string{"id:review", "review-2", "1/2 linked", "12:27", "14:27"} {
			if strings.Count(text, want) != 1 {
				t.Errorf("missing or repeated %q at %d columns:\n%s", want, width, text)
			}
		}
		if strings.Count(text, "  Review") != 2 || strings.Contains(text, "13:27") {
			t.Fatalf("lost a title or used stale task time:\n%s", text)
		}
		for _, line := range strings.Split(text, "\n") {
			if terminal.Width(line) > width {
				t.Fatalf("overflow at %d columns: %q", width, line)
			}
		}
	}
}

func TestTaskKeysRoundTripThroughResolver(t *testing.T) {
	tasks := []*state.Task{
		{ID: "window-12345678-1234-40fd-ad1f-d606d06a6386", Root: "/work/app"},
		{ID: "window-12345678-5678-40fd-ad1f-d606d06a6387", Root: "/work/app"},
		{ID: "archive", Name: "window-12345678-1234", WindowID: "window-12345678-5678", Status: "archived"},
		{ID: "auth", Name: "id:archive"},
		{ID: "id:archive"},
		{ID: "--help"},
		{ID: "other", Name: "--all"},
		{ID: "first", Name: "Σ"},
		{ID: "second", Name: "ς"},
	}
	reg := state.Registry{Tasks: map[string]*state.Task{}}
	for _, task := range tasks {
		reg.Tasks[task.ID] = task
	}
	index := indexTaskKeys(tasks)
	for _, task := range tasks {
		label := display.TaskTitle(task)
		query := index.selector(task, label)
		if query == "" {
			query = label
		}
		if found, err := reg.FindTask(query); err != nil || found != task || strings.HasPrefix(query, "-") {
			t.Errorf("selector %q for %s resolved to %+v, %v", query, task.ID, found, err)
		}
	}
}

func TestTTYRetainsIdentifiersAndActualOutcomes(t *testing.T) {
	const id = "chat-a86a3041-1127-4a45-aea1-568014eb0e06"
	task := &state.Task{ID: "auth", Name: "登录", Root: "/repo/登录", Status: "closed", Panes: []state.TaskPane{{Alias: "@lead", Harness: "codex", Lead: true, AgentSessionID: id}}}
	agent := &state.Agent{Block: "block:1", TaskID: task.ID, Alias: "@lead", Result: "\x1b]52;a;secret\aReview\u202e"}
	message := mailbox.Message{ID: "m_1", Status: "uncertain", ToBlock: agent.Block, ToAlias: agent.Alias}
	reg := &state.Registry{Tasks: map[string]*state.Task{task.ID: task}, Messages: []state.Message{message}}
	text := renderCLI(t, 28, func(c *console) {
		c.taskInfo(task, true, team.Resolved{})
		c.resumed(layout.ResumeResult{Task: task, Panes: []layout.ResumePaneResult{{Alias: "@lead", Harness: "codex", FallbackReason: "not available"}}})
		c.status([]statusRow{{Agent: agent, Status: rex.StatusBlocked, Pending: true, queueHead: message.Status}}, reg, true)
		c.delivery(mailbox.DeliveryResult{Message: message})
		c.doctor(config.Paths{}, "/tmp/bin/rex", []config.HarnessStatus{{Harness: config.Harness{Name: "codex", InstallHint: "enable codex"}}})
	})
	for _, want := range []string{id, "@lead", "Fresh", "not available", "blocked", "uncertain", "m_1", "Review", "Not found", "enable codex"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "secret") || strings.Contains(text, "Resumed") {
		t.Fatalf("unsafe or misleading output:\n%s", text)
	}
}

func TestConsoleDoesNotStylePipes(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	if tty(w) != nil || tty(&bytes.Buffer{}) != nil {
		t.Fatal("noninteractive reports must use plain output")
	}
}

func TestTTYNarrowActivityKeepsRoutingAndLiveState(t *testing.T) {
	agent := &state.Agent{Block: "b2", Alias: "@dev", Phase: "ready", TaskID: "review"}
	message := mailbox.Message{ID: "m_2", FromAlias: "@lead", ToAlias: "@dev", InReplyTo: "m_1", Status: "queued", Body: "请检查改动", CreatedAt: time.Date(2024, 4, 12, 16, 38, 0, 0, time.Local)}
	text := renderCLI(t, 24, func(c *console) {
		c.status([]statusRow{{Agent: agent, Status: rex.StatusBlocked, Pending: true, queueHead: "uncertain"}}, &state.Registry{}, false)
		c.chat([]mailbox.Message{message})
		c.delivery(mailbox.DeliveryResult{Message: message})
		c.doctor(config.Paths{}, "/bin/rex", []config.HarnessStatus{{Harness: config.Harness{Name: "custom", DisplayName: "Very long custom CLI name", InstallHint: "Install the custom CLI and add it to PATH"}}})
	})
	if strings.Contains(text, "ready") || strings.Contains(text, "b2") {
		t.Fatal("compact status duplicated phase or block", text)
	}
	for _, want := range []string{"@dev  ! Blocked", "uncertain", "@lead to @dev", "16:38", message.Body, "reply queued to @dev", message.ID, "custom", "PATH"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q:\n%s", want, text)
		}
	}
	for _, line := range strings.Split(text, "\n") {
		if terminal.Width(line) > 24 {
			t.Fatalf("overflow: %q", line)
		}
	}
}

func TestTTYStatusShowsOnlyCurrentTaskQueue(t *testing.T) {
	client := rex.NewMockClient()
	agent := &state.Agent{Block: "worker", Session: "s", Window: "w", Alias: "@dev", TaskID: "current", Task: "demo"}
	client.Blocks[agent.Block] = rex.Block{ID: agent.Block, SessionID: "s", WindowID: "w", Label: agent.Alias, ProgramStatus: rex.StatusIdle}
	reg := &state.Registry{
		Agents: map[string]*state.Agent{agent.Block: agent},
		Messages: []state.Message{
			{ToBlock: agent.Block, TaskID: "before", Status: "uncertain"},
			{ToBlock: agent.Block, TaskID: "current", Status: "queued"},
		},
	}
	rows := collectStatus(client, reg, agent, "", "")
	text := renderCLI(t, 60, func(c *console) { c.status(rows, reg, false) })
	if !strings.Contains(text, "queued") || strings.Contains(text, "uncertain") {
		t.Fatal(text)
	}
	raw, err := json.Marshal(rows)
	if err != nil || bytes.Contains(raw, []byte("queued")) || !bytes.Contains(raw, []byte(`"Pending":true`)) {
		t.Fatalf("changed JSON contract: %q, %v", raw, err)
	}
}
