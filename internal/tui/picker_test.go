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
			ID: "window-01ab0001-aaaa-7000-8000-000000005c11", Root: "/Users/dev/empty",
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
		ProjectRoot:  "/Users/dev/empty",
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
	if len(m.rows(false)) != 2 {
		t.Fatalf("expected 2 closed rows, got %d", len(m.rows(false)))
	}

	// Navigate across the next project's heading and then to its child.
	m.HandleEvent(Event{Key: KeyDown})
	if m.selectedProjectRec() == nil {
		t.Fatal("expected a parent row")
	}
	m.HandleEvent(Event{Key: KeyDown})
	if m.selectedTask().ID != "auth-refactor" {
		t.Fatalf("expected auth-refactor after KeyDown, got %s", m.selectedTask().ID)
	}
	res, done := m.HandleEvent(Event{Kind: EventKey, Key: KeyRune, Rune: 'f'})
	if !done || res.Action != ActionResumeFresh || res.TaskID != "auth-refactor" {
		t.Fatalf("expected ActionResumeFresh for auth-refactor, got %+v done=%v", res, done)
	}

	// Mouse click selects row 0; double-click resumes it.
	row0 := m.rows(false)[0].box
	res, done = m.HandleEvent(Event{Kind: EventMouse, Mouse: MouseLeftPress, MouseX: row0.x1 + 2, MouseY: row0.y1})
	if done || m.selected != 1 {
		t.Fatalf("expected single click to select row 0 without exiting, selected=%d done=%v", m.selected, done)
	}
	now = now.Add(200 * time.Millisecond)
	res, done = m.HandleEvent(Event{Kind: EventMouse, Mouse: MouseLeftPress, MouseX: row0.x1 + 2, MouseY: row0.y1})
	if !done || res.Action != ActionResume || res.TaskID != "window-01ab0001-aaaa-7000-8000-000000005c11" {
		t.Fatalf("expected double click to resume row 0, got %+v done=%v", res, done)
	}

	// Mouse wheel down moves selection.
	m.HandleEvent(Event{Kind: EventMouse, Mouse: MouseWheelDown})
	if m.selected != 2 {
		t.Fatalf("expected wheel down to move selection to the next parent, got %d", m.selected)
	}

	// Open the filter and choose All, including archived tasks.
	m.HandleEvent(keyRune('s'))
	m.Render(110, 26)
	allPill := m.scopeHits[2].box
	m.HandleEvent(Event{Kind: EventMouse, Mouse: MouseLeftPress, MouseX: allPill.x1, MouseY: allPill.y1})
	if m.scope != ScopeAll || len(m.visibleTasks()) != 4 {
		t.Fatalf("expected ScopeAll with 4 tasks, scope=%v count=%d", m.scope, len(m.visibleTasks()))
	}

	if m.selectedProjectRec() == nil || m.selectedProjectRec().Root != "/Users/dev/app" {
		t.Fatal("filter change lost the selected project")
	}

	// A task-only match focuses the child even when its parent was selected.
	m.HandleEvent(Event{Kind: EventKey, Key: KeyRune, Rune: '/'})
	for _, r := range "登录" {
		m.HandleEvent(Event{Kind: EventKey, Key: KeyRune, Rune: r})
	}
	m.HandleEvent(Event{Kind: EventKey, Key: KeyEnter})
	if len(m.visibleTasks()) != 1 || m.selectedTask() == nil || m.selectedTask().ID != "auth-refactor" {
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

func TestPickerPreviewMatchesRequestedRestore(t *testing.T) {
	tasks := sampleTasks()
	tasks[0].Panes[1].Closed = true
	tasks[0].Panes[1].AgentSessionID = "old-worker-chat"
	for _, tc := range []struct {
		restore RestoreOptions
		want    []string
		absent  []string
	}{
		{RestoreOptions{}, []string{"↵ Resume", "? Actions", "1/1 linked", "Board 16%"}, []string{"@researcher"}},
		{RestoreOptions{AllPanes: true}, []string{"↵ Resume", "@researcher", "2/2 linked", "Board 16%"}, nil},
		{RestoreOptions{NoBoard: true}, []string{"↵ Resume", "1/1 linked", "Board off"}, []string{"@researcher"}},
		{RestoreOptions{Fresh: true}, []string{"↵ Fresh", "1 new chat", "Board 16%"}, []string{"↵ Resume", "f Fresh", "linked", "✓", "@researcher"}},
		{RestoreOptions{Fresh: true, AllPanes: true, NoBoard: true}, []string{"↵ Fresh", "@researcher", "2 new chats", "Board off"}, []string{"↵ Resume", "f Fresh", "linked", "✓"}},
	} {
		m := NewPickerModel(PickerOptions{Tasks: tasks, Restore: tc.restore})
		frame := stripANSI(m.Render(120, 24))
		for _, text := range tc.want {
			if !strings.Contains(frame, text) {
				t.Fatalf("%+v missing %q:\n%s", tc.restore, text, frame)
			}
		}
		for _, text := range tc.absent {
			if strings.Contains(frame, text) {
				t.Fatalf("%+v unexpected %q:\n%s", tc.restore, text, frame)
			}
		}
		m.HandleEvent(Event{Key: KeyRight})
		details := stripANSI(m.Render(100, 24))
		if strings.Contains(details, "old-worker-chat") != (tc.restore.AllPanes && !tc.restore.Fresh) ||
			strings.Contains(details, tasks[0].Panes[0].AgentSessionID) == tc.restore.Fresh {
			t.Fatalf("unexpected conversation in details for %+v:\n%s", tc.restore, details)
		}
		m.HandleEvent(Event{Key: KeyLeft})
		m.Render(34, 10)
		row := clickCenter(m.rows(false)[0].box)
		want := ActionResume
		if tc.restore.Fresh {
			want = ActionResumeFresh
		}
		for _, events := range [][]Event{{{Key: KeyEnter}}, {clickCenter(m.buttonHits[0].box)}, {row, row}} {
			for i, event := range events {
				result, done := m.HandleEvent(event)
				last := i == len(events)-1
				if done != last || done && (result.TaskID != tasks[0].ID || result.Action != want || result.TaskStatus != tasks[0].Status) {
					t.Fatalf("%+v action %+v for %v", tc.restore, result, events)
				}
			}
		}
		if got, done := m.HandleEvent(keyRune('f')); !done || got.Action != ActionResumeFresh {
			t.Fatalf("Fresh shortcut lost for %+v", tc.restore)
		}
	}
	if tasks[0].Panes[0].AgentSessionID == "" || !tasks[0].Panes[1].Closed || !tasks[0].Layout.ShowBoard {
		t.Fatal("preview changed the saved snapshot")
	}
}

func TestRestoreFlagsCannotChangeLiveTabOrRestoreWithoutLead(t *testing.T) {
	tasks := sampleTasks()
	tasks[0].Status = state.TaskStatusActive
	tasks[0].Panes[1].Closed = true
	tasks[1].Panes[0].Lead = false
	m := NewPickerModel(PickerOptions{Tasks: tasks, InitialScope: ScopeAll,
		Restore: RestoreOptions{Fresh: true, AllPanes: true, NoBoard: true}})
	frame := stripANSI(m.Render(110, 26))
	if !strings.Contains(frame, "↵ Focus") || !strings.Contains(frame, "Board 16%") || !strings.Contains(frame, "1/1 linked") ||
		strings.Contains(frame, "Fresh") || strings.Contains(frame, "@researcher") {
		t.Fatal(frame)
	}
	if _, done := m.HandleEvent(keyRune('f')); done {
		t.Fatal("Fresh available for a live tab")
	}
	if got, done := m.HandleEvent(Event{Key: KeyEnter}); !done || got.TaskStatus != state.TaskStatusActive || got.Action != ActionResume {
		t.Fatal(got)
	}
	m.HandleEvent(Event{Key: KeyDown})
	m.HandleEvent(Event{Key: KeyDown})
	if m.selectedTask() == nil || m.selectedTask().HasLead() {
		t.Fatal("test did not reach child")
	}
	for _, event := range []Event{{Key: KeyEnter}, keyRune('f')} {
		if _, done := m.HandleEvent(event); done {
			t.Fatal("offered a restore without a lead")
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

	// 1. Neither project nor session exists -> preview shows "No team file".
	plainBlank := stripANSI(m.Render(110, 26))
	if !strings.Contains(plainBlank, "No team file") {
		t.Fatalf("expected preview to show 'No team file' when no team.md exists, got:\n%s", plainBlank)
	}

	// 2. Project-level team.md exists (while Task.TeamFile points to non-existent session file) -> preview shows "Project team".
	if err := os.WriteFile(projectTeamFile, []byte("---\nlead: lead\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	plainProj := stripANSI(m.Render(110, 26))
	if !strings.Contains(plainProj, "Project team") {
		t.Fatalf("expected preview to show 'Project team' when project team.md exists, got:\n%s", plainProj)
	}

	// 3. Session-level team.md exists for second task -> selecting it shows "Task team".
	if err := os.WriteFile(sessionTeamFile2, []byte("---\nlead: lead\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m.HandleEvent(Event{Kind: EventKey, Key: KeyDown})
	plainSess := stripANSI(m.Render(110, 26))
	if !strings.Contains(plainSess, "Task team") {
		t.Fatalf("expected preview to show 'Task team' when session team.md exists, got:\n%s", plainSess)
	}
}
