package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/state"
)

func TestParseEvent(t *testing.T) {
	tests := []struct {
		name  string
		input []byte
		want  Event
		size  int
	}{
		{"csi up", []byte("\x1b[A"), Event{Kind: EventKey, Key: KeyUp}, 3},
		{"csi down", []byte("\x1b[B"), Event{Kind: EventKey, Key: KeyDown}, 3},
		{"ss3 up", []byte("\x1bOA"), Event{Kind: EventKey, Key: KeyUp}, 3},
		{"shift tab", []byte("\x1b[Z"), Event{Kind: EventKey, Key: KeyShiftTab}, 3},
		{"pgdn", []byte("\x1b[6~"), Event{Kind: EventKey, Key: KeyPgDn}, 4},
		{"enter", []byte("\r"), Event{Kind: EventKey, Key: KeyEnter}, 1},
		{"backspace", []byte{0x7f}, Event{Kind: EventKey, Key: KeyBackspace}, 1},
		{"utf8 rune", []byte("调研"), Event{Kind: EventKey, Key: KeyRune, Rune: '调'}, 3},
		{"sgr click", []byte("\x1b[<0;12;5M"), Event{Kind: EventMouse, Mouse: MouseLeftPress, MouseX: 12, MouseY: 5}, 10},
		{"sgr release", []byte("\x1b[<0;12;5m"), Event{Kind: EventMouse, Mouse: MouseOther, MouseX: 12, MouseY: 5}, 10},
		{"sgr wheel up", []byte("\x1b[<64;20;8M"), Event{Kind: EventMouse, Mouse: MouseWheelUp, MouseX: 20, MouseY: 8}, 11},
		{"sgr wheel down", []byte("\x1b[<65;20;8M"), Event{Kind: EventMouse, Mouse: MouseWheelDown, MouseX: 20, MouseY: 8}, 11},
		{"x10 click", []byte{'\x1b', '[', 'M', 32, 32 + 7, 32 + 4}, Event{Kind: EventMouse, Mouse: MouseLeftPress, MouseX: 7, MouseY: 4}, 6},
		{"lone esc incomplete", []byte{0x1b}, Event{}, 0},
	}

	for _, tc := range tests {
		got, n := ParseEvent(tc.input)
		if got != tc.want || n != tc.size {
			t.Fatalf("%s: got (%+v, %d), want (%+v, %d)", tc.name, got, n, tc.want, tc.size)
		}
	}
}

func sampleTasks() []*state.Task {
	now := time.Date(2026, 12, 25, 15, 18, 0, 0, time.UTC)
	return []*state.Task{
		{
			ID: "window-01a27852-9948-7854-9f5b-7c1ffc8a5c11", Root: "/Users/dev/empty",
			Status: state.TaskStatusClosed, UpdatedAt: now, ClosedAt: now,
			Layout: state.TaskLayout{ShowBoard: true, BoardRatio: 16},
			Panes: []state.TaskPane{
				{Order: 0, Alias: "@lead", Lead: true, Harness: "codex", Model: "default", AgentSessionID: "01a2a7a5-1111-77a3-8dc7-000000000001"},
				{Order: 1, Alias: "@researcher", Harness: "agy", Model: "default"},
			},
		},
		{
			ID: "auth-refactor", Name: "登录重构", Root: "/Users/dev/app",
			Status: state.TaskStatusClosed, UpdatedAt: now.Add(-time.Hour), ClosedAt: now.Add(-time.Hour),
			Panes: []state.TaskPane{
				{Order: 0, Alias: "@lead", Lead: true, Harness: "codex", Model: "gpt-5.3-codex", AgentSessionID: "01a2a7a5-2222-77a3-8dc7-000000000002"},
			},
		},
		{
			ID: "live-tab", Name: "进行中任务", Root: "/Users/dev/app",
			Status: state.TaskStatusActive, UpdatedAt: now.Add(time.Minute),
			Panes: []state.TaskPane{
				{Order: 0, Alias: "@lead", Lead: true, Harness: "codex"},
			},
		},
		{
			ID: "old-arch", Name: "已归档", Root: "/Users/dev/other",
			Status: state.TaskStatusArchived, UpdatedAt: now.Add(-24 * time.Hour),
		},
	}
}

func TestPickerNavigationSearchActionsAndMouse(t *testing.T) {
	now := time.Date(2026, 12, 25, 15, 20, 0, 0, time.UTC)
	var renamedTo, archivedID, deletedID string
	m := NewPickerModel(PickerOptions{
		Tasks:        sampleTasks(),
		ProjectRoot:  "/Users/dev/app",
		InitialScope: ScopeClosed,
		OnRename: func(id, name string) (*state.Task, error) {
			renamedTo = id + ":" + name
			return nil, nil
		},
		OnArchive: func(id string) (*state.Task, error) {
			archivedID = id
			return nil, nil
		},
		OnDelete: func(id string) error {
			deletedID = id
			return nil
		},
	})
	m.nowFn = func() time.Time { return now }

	// Render populates hit-test coordinates.
	_ = m.Render(110, 26)
	if len(m.rowHits) != 2 {
		t.Fatalf("expected 2 closed rows, got %d", len(m.rowHits))
	}

	// Arrow navigation + Enter.
	m.HandleEvent(Event{Kind: EventKey, Key: KeyDown})
	if m.selectedTask().ID != "auth-refactor" {
		t.Fatalf("expected auth-refactor after KeyDown, got %s", m.selectedTask().ID)
	}
	res, done := m.HandleEvent(Event{Kind: EventKey, Key: KeyRune, Rune: 'f'})
	if !done || res.Action != ActionResumeFresh || res.TaskID != "auth-refactor" {
		t.Fatalf("expected ActionResumeFresh for auth-refactor, got %+v done=%v", res, done)
	}

	// Mouse click selects row 0; double-click resumes it.
	row0 := m.rowHits[0].box
	res, done = m.HandleEvent(Event{Kind: EventMouse, Mouse: MouseLeftPress, MouseX: row0.x1 + 2, MouseY: row0.y1})
	if done || m.selected != 0 {
		t.Fatalf("expected single click to select row 0 without exiting, selected=%d done=%v", m.selected, done)
	}
	now = now.Add(200 * time.Millisecond)
	res, done = m.HandleEvent(Event{Kind: EventMouse, Mouse: MouseLeftPress, MouseX: row0.x1 + 2, MouseY: row0.y1})
	if !done || res.Action != ActionResume || res.TaskID != "window-01a27852-9948-7854-9f5b-7c1ffc8a5c11" {
		t.Fatalf("expected double click to resume row 0, got %+v done=%v", res, done)
	}

	// Mouse wheel down moves selection.
	m.HandleEvent(Event{Kind: EventMouse, Mouse: MouseWheelDown})
	if m.selected != 1 {
		t.Fatalf("expected wheel down to move selection to 1, got %d", m.selected)
	}

	// Clicking "All" scope pill reveals archived task too.
	allPill := m.scopeHits[2].box
	m.HandleEvent(Event{Kind: EventMouse, Mouse: MouseLeftPress, MouseX: allPill.x1, MouseY: allPill.y1})
	if m.scope != ScopeAll || len(m.visibleTasks()) != 4 {
		t.Fatalf("expected ScopeAll with 4 tasks, scope=%v count=%d", m.scope, len(m.visibleTasks()))
	}

	// Live search filters down to CJK name.
	m.HandleEvent(Event{Kind: EventKey, Key: KeyRune, Rune: '/'})
	for _, r := range "登录" {
		m.HandleEvent(Event{Kind: EventKey, Key: KeyRune, Rune: r})
	}
	m.HandleEvent(Event{Kind: EventKey, Key: KeyEnter})
	if len(m.visibleTasks()) != 1 || m.visibleTasks()[0].ID != "auth-refactor" {
		t.Fatalf("expected live search to match auth-refactor, got %+v", m.visibleTasks())
	}

	// Rename inline.
	m.HandleEvent(Event{Kind: EventKey, Key: KeyRune, Rune: 'r'})
	m.HandleEvent(Event{Kind: EventKey, Key: KeyRune, Rune: '!'})
	m.HandleEvent(Event{Kind: EventKey, Key: KeyEnter})
	if renamedTo != "auth-refactor:登录重构!" {
		t.Fatalf("unexpected rename callback arg: %q", renamedTo)
	}

	// Archive inline.
	m.HandleEvent(Event{Kind: EventKey, Key: KeyRune, Rune: 'a'})
	if archivedID != "auth-refactor" {
		t.Fatalf("unexpected archive callback arg: %q", archivedID)
	}

	// Clear search and delete with confirmation.
	m.HandleEvent(Event{Kind: EventKey, Key: KeyEsc})
	m.HandleEvent(Event{Kind: EventKey, Key: KeyRune, Rune: 'd'})
	m.HandleEvent(Event{Kind: EventKey, Key: KeyRune, Rune: 'y'})
	if deletedID == "" {
		t.Fatalf("expected delete callback to fire on confirmation")
	}
}

func TestRenderBoundsWideAndNarrowWithCJK(t *testing.T) {
	m := NewPickerModel(PickerOptions{
		Tasks:        sampleTasks(),
		ProjectRoot:  "/Users/dev/app",
		InitialScope: ScopeAll,
	})
	for _, dims := range [][2]int{{64, 20}, {76, 22}, {100, 26}, {128, 32}} {
		w, h := dims[0], dims[1]
		out := m.Render(w, h)
		lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
		if len(lines) > h {
			t.Fatalf("dims %dx%d: produced %d lines (> %d)", w, h, len(lines), h)
		}
		for i, line := range lines {
			dw := displayWidth(stripANSI(line))
			if dw > w {
				t.Fatalf("dims %dx%d line %d exceeds width (%d > %d): %q", w, h, i+1, dw, w, stripANSI(line))
			}
		}
	}
}

func TestPickerPreviewTeamScope(t *testing.T) {
	tmp := t.TempDir()
	paths := config.NewPaths(filepath.Join(tmp, "cfg"), filepath.Join(tmp, "state"))
	if err := paths.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	projDir := filepath.Join(tmp, "demo")
	if err := os.MkdirAll(filepath.Join(projDir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	projRoot, err := config.ResolveProjectRoot(projDir)
	if err != nil {
		t.Fatal(err)
	}
	projKey := config.ProjectKey(projRoot)
	projectTeamFile := paths.ProjectTeamFilePath(projKey)
	sessionTeamFile1 := paths.TaskTeamFilePath(projKey, "t-proj")
	sessionTeamFile2 := paths.TaskTeamFilePath(projKey, "t-sess")
	now := time.Date(2026, 12, 25, 16, 0, 0, 0, time.UTC)

	tasks := []*state.Task{
		{
			ID: "t-proj", Name: "uses-project", Project: projKey, Root: projRoot,
			TeamFile: sessionTeamFile1, Status: state.TaskStatusClosed,
			UpdatedAt: now, ClosedAt: now,
			Layout: state.TaskLayout{ShowBoard: true, BoardRatio: 16},
		},
		{
			ID: "t-sess", Name: "uses-session", Project: projKey, Root: projRoot,
			TeamFile: sessionTeamFile2, Status: state.TaskStatusClosed,
			UpdatedAt: now.Add(-time.Minute), ClosedAt: now.Add(-time.Minute),
			Layout: state.TaskLayout{ShowBoard: true, BoardRatio: 16},
		},
	}

	m := NewPickerModel(PickerOptions{
		Tasks:        tasks,
		Paths:        paths,
		ProjectRoot:  projRoot,
		InitialScope: ScopeClosed,
	})

	// 1. Neither project nor session exists -> preview shows "team blank".
	plainBlank := stripANSI(m.Render(110, 26))
	if !strings.Contains(plainBlank, "team blank") {
		t.Fatalf("expected preview to show 'team blank' when no team.md exists, got:\n%s", plainBlank)
	}

	// 2. Project-level team.md exists (while Task.TeamFile points to non-existent session file) -> preview shows "team project".
	if err := os.WriteFile(projectTeamFile, []byte("---\nlead: lead\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	plainProj := stripANSI(m.Render(110, 26))
	if !strings.Contains(plainProj, "team project") {
		t.Fatalf("expected preview to show 'team project' when project team.md exists, got:\n%s", plainProj)
	}

	// 3. Session-level team.md exists for second task -> selecting it shows "team session".
	if err := os.WriteFile(sessionTeamFile2, []byte("---\nlead: lead\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m.HandleEvent(Event{Kind: EventKey, Key: KeyDown})
	plainSess := stripANSI(m.Render(110, 26))
	if !strings.Contains(plainSess, "team session") {
		t.Fatalf("expected preview to show 'team session' when session team.md exists, got:\n%s", plainSess)
	}
}
