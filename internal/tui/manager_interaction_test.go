package tui

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/state"
)

func managerFixture() ManagerOptions {
	return ManagerOptions{Tasks: sampleTasks(), Projects: sampleProjects(), InitialScope: ScopeAll}
}

func TestManagerFocusIsTheOnlyLaunchActionForActiveTasks(t *testing.T) {
	opts := managerFixture()
	opts.InitialScope = ScopeActive
	m := NewManagerModel(opts)
	plain := stripANSI(m.Render(110, 24))
	if !strings.Contains(plain, "↵ Focus") || strings.Contains(plain, "Fresh") || strings.Contains(plain, "Archive") || strings.Contains(plain, "Delete") {
		t.Fatalf("invalid live task actions:\n%s", plain)
	}
	for _, key := range "fFaAdD" {
		if _, done := m.HandleEvent(keyRune(key)); done || m.busy() || m.revision != 0 {
			t.Fatalf("disabled shortcut %q acted on an active task", key)
		}
	}
	for _, ev := range []Event{{Key: KeyEnter}, clickCenter(findButtonHit(t, m.buttonHits, "resume").box)} {
		res, done := m.HandleEvent(ev)
		if !done || res.Action != ManagerResume || res.TaskStatus != state.TaskStatusActive || res.TaskID != "live-tab" {
			t.Fatalf("expected focus only, got %+v", res)
		}
	}
	m.nowFn = func() time.Time { return time.Unix(1, 0) }
	click := clickCenter(m.rows(false)[0].box)
	m.HandleEvent(click)
	if res, done := m.HandleEvent(click); !done || res.TaskStatus != state.TaskStatusActive {
		t.Fatalf("double-click result %+v", res)
	}
	picker := NewPickerModel(PickerOptions{Tasks: sampleTasks(), InitialScope: ScopeActive})
	picker.HandleEvent(keyRune('p'))
	if picker.selectedProjectRec() == nil || picker.current().group.Registered {
		t.Fatal("picker should have a context-only parent")
	}
	picker.HandleEvent(keyRune('t'))
	if result, done := picker.HandleEvent(Event{Key: KeyEnter}); !done || result.Action != ActionResume || result.TaskStatus != state.TaskStatusActive {
		t.Fatalf("picker result %+v", result)
	}
}

func TestManagerUnavailableActions(t *testing.T) {
	opts := managerFixture()
	opts.Tasks = opts.Tasks[3:] // archived, with no panes to restore
	m := NewManagerModel(opts)
	for _, ev := range []Event{{Key: KeyEnter}, keyRune('f'), keyRune('a')} {
		if _, done := m.HandleEvent(ev); done || m.revision != 0 {
			t.Fatalf("unsupported archived action %+v", ev)
		}
	}
	m.HandleEvent(keyRune('4'))
	out := stripANSI(m.Render(80, 18))
	if m.scope != ScopeActive || !strings.Contains(out, "No active tasks") || len(m.buttonHits) != 1 || m.buttonHits[0].action != "quit" {
		t.Fatalf("empty scope rendered unavailable actions:\n%s", out)
	}
	for _, invalid := range []config.ProjectRecord{{Root: "/work"}, {Key: "missing-root"}} {
		m := NewManagerModel(ManagerOptions{Projects: []config.ProjectRecord{invalid}, InitialFocus: FocusProject})
		if _, done := m.HandleEvent(Event{Key: KeyEnter}); done {
			t.Fatalf("opened unverified project %+v", invalid)
		}
	}
}

func TestManagerTreeSearchAndDrillDown(t *testing.T) {
	m := NewManagerModel(managerFixture())
	m.Render(34, 10)
	m.HandleEvent(clickCenter(findButtonHit(t, m.auxHits, "search").box))
	m.HandleEvent(Event{Kind: EventPaste, Text: "BACKEND"})
	m.HandleEvent(Event{Key: KeyEnter})
	if m.branches != 1 || len(m.nodes) != 3 || m.nodes[0].group.Project.Key != "proj-app" {
		t.Fatalf("repository search lost children: %+v", m.nodes)
	}
	m.parent()
	m.Render(34, 10)
	m.HandleEvent(clickCenter(findButtonHit(t, m.auxHits, "tasks").box))
	if m.selectedTask().ID != "auth-refactor" || m.query != "BACKEND" {
		t.Fatal("entering project lost its search")
	}
	m.Render(34, 10)
	m.HandleEvent(clickCenter(findButtonHit(t, m.auxHits, "details").box))
	if !m.details || !strings.Contains(stripANSI(m.Render(34, 10)), "← Back") {
		t.Fatal("missing expanded details")
	}
	m.HandleEvent(clickCenter(findButtonHit(t, m.auxHits, "back").box))
	if m.details || m.selectedTask().ID != "auth-refactor" {
		t.Fatal("back lost selection")
	}
	m.HandleEvent(Event{Key: KeyLeft})
	if m.selectedProjectRec() == nil || m.query != "BACKEND" {
		t.Fatal("missing parent while searching")
	}
	m.HandleEvent(Event{Key: KeyEsc})
	if m.query != "" || len(m.nodes) != 7 || m.selectedProjectRec().Key != "proj-app" {
		t.Fatal("clearing search changed project")
	}
	m.HandleEvent(Event{Key: KeyLeft})
	m.HandleEvent(keyRune('/'))
	m.HandleEvent(Event{Kind: EventPaste, Text: "登录"})
	m.HandleEvent(Event{Key: KeyEnter})
	if len(m.nodes) != 2 || m.nodes[0].group.Project.Key != "proj-app" || m.nodes[1].task.ID != "auth-refactor" {
		t.Fatal("search should reveal matching task and parent only")
	}
	m.HandleEvent(Event{Key: KeyEsc})
	if !m.folds()[m.nodes[2].group.id] || len(m.nodes) != 5 {
		t.Fatal("search destroyed collapse state")
	}
}

func TestManagerExpandedDetailsScrollWithoutMovingSelection(t *testing.T) {
	opts := managerFixture()
	for i := 1; i <= 12; i++ {
		opts.Tasks[0].Panes = append(opts.Tasks[0].Panes, state.TaskPane{Alias: fmt.Sprintf("@worker-%02d", i), Order: i + 1})
	}
	m := NewManagerModel(opts)
	m.HandleEvent(Event{Key: KeyRight})
	m.Render(34, 10)
	m.HandleEvent(Event{Kind: EventMouse, Mouse: MouseWheelDown})
	if m.detailScroll != 1 || m.selected != 1 {
		t.Fatal("wheel changed underlying selection")
	}
	m.HandleEvent(Event{Key: KeyEnd})
	if out := stripANSI(m.Render(34, 10)); !strings.Contains(out, "@worker-12") || len(m.rowHits) != 0 {
		t.Fatalf("missing final member or stale list hit targets:\n%s", out)
	}
	m.Render(120, 60)
	if m.detailScroll != 0 || m.selected != 1 {
		t.Fatal("detail scroll not clamped on resize")
	}
	m.HandleEvent(Event{Key: KeyEsc})
	if m.details || m.selected != 1 {
		t.Fatal("Esc should return to the same task")
	}
}

func TestManagerEditorPastesAndGraphemeBoundaries(t *testing.T) {
	opts := managerFixture()
	var name string
	opts.OnRename = func(id, s string) (*state.Task, error) { name = s; return nil, nil }
	m := NewManagerModel(opts)
	if _, done := m.HandleEvent(Event{Kind: EventPaste, Text: "q\rdy"}); done || m.busy() || m.revision != 0 {
		t.Fatal("normal-mode paste ran a shortcut")
	}
	for _, ev := range []Event{
		keyRune('r'), {Key: KeyCtrlU},
		{Kind: EventPaste, Text: "前e\u0301👨‍👩‍👦后"},
		{Key: KeyLeft}, {Key: KeyBackspace}, {Key: KeyLeft}, {Key: KeyDelete},
		{Key: KeyHome}, {Key: KeyRight}, {Kind: EventPaste, Text: "q\r\ndy\x1b[31m"},
		{Key: KeyEnd}, keyRune('!'),
	} {
		if _, done := m.HandleEvent(ev); done {
			t.Fatalf("editing unexpectedly quit on %+v", ev)
		}
	}
	m.Render(34, 10)
	m.HandleEvent(clickCenter(findButtonHit(t, m.buttonHits, "save").box))
	if name != "前q dy后!" || m.selectedTask().Name != name || opts.Tasks[0].Name != "" {
		t.Fatalf("rename or snapshot isolation failed: %q", name)
	}
}

func TestManagerModalOnlyConfirmsAnExplicitChoice(t *testing.T) {
	for _, tab := range []TreeFocus{FocusTask, FocusProject} {
		opts := managerFixture()
		opts.InitialFocus = tab
		var removed []string
		remove := func(id string) error { removed = append(removed, id); return nil }
		opts.OnDelete, opts.OnForget = remove, remove
		m := NewManagerModel(opts)
		m.Render(110, 26)
		key, id := 'd', opts.Tasks[0].ID
		if tab == FocusProject {
			key, id = 'f', opts.Projects[1].Key
		}
		m.HandleEvent(keyRune(key))
		// A stale click must not leak to the old view before the next draw.
		m.HandleEvent(clickCenter(m.rowHits[len(m.rowHits)-1].box))
		m.Render(34, 10)
		for _, ev := range []Event{{Key: KeyDown}, {Key: KeyEnter}, keyRune('d'), keyRune('f'), keyRune('p'), keyRune('t'),
			{Kind: EventMouse, Mouse: MouseWheelDown}, {Kind: EventPaste, Text: "y\r"}} {
			if _, done := m.HandleEvent(ev); done || !m.busy() || (m.selectedProjectRec() != nil) != (tab == FocusProject) || len(removed) != 0 || m.targetID != id {
				t.Fatalf("dialog lost its target on %+v", ev)
			}
		}
		if len(m.scopeHits)+len(m.auxHits)+len(m.rowHits)+len(m.previewHits) != 0 {
			t.Fatal("background hit regions remained active")
		}
		hits := m.buttonHits
		m.HandleEvent(clickCenter(findButtonHit(t, hits, "cancel").box))
		if m.busy() || len(removed) != 0 {
			t.Fatal("cancel changed data")
		}
		m.HandleEvent(keyRune(key))
		m.Render(34, 10)
		hits = m.buttonHits
		m.HandleEvent(clickCenter(findButtonHit(t, hits, "confirm").box))
		if m.busy() || len(removed) != 1 || removed[0] != id {
			t.Fatalf("unexpected deletion: %v", removed)
		}
	}
}

func TestConfirmationNeverOverlapsOriginalActions(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	for _, view := range []string{"closed", "fresh", "empty", "archived", "archived-empty", "project", "project-no-root"} {
		opts := managerFixture()
		key := 'd'
		if strings.HasPrefix(view, "project") {
			opts.InitialFocus, key = FocusProject, 'f'
			if view == "project-no-root" {
				opts.Projects[0].Root = ""
			}
		}
		if strings.HasPrefix(view, "archived") {
			opts.Tasks[0].Status = state.TaskStatusArchived
		}
		if strings.HasSuffix(view, "empty") {
			opts.Tasks[0].Panes = nil
		}
		m := NewManagerModel(opts)
		m.restore.Fresh = view == "fresh"
		for _, w := range []int{1, 4, 8, 11, 13, 16, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 30, 34, 40, 55, 61, 62, 63, 80, 120} {
			for _, h := range []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 12, 18, 26} {
				m.Render(w, h)
				original := m.buttonHits
				trigger := keyRune(key)
				for _, button := range original {
					if button.action == "delete" || button.action == "forget" {
						trigger = clickCenter(button.box)
					}
				}
				m.HandleEvent(trigger)
				frame := m.Render(w, h)
				if !m.busy() {
					t.Fatalf("%s %dx%d did not open a confirmation", view, w, h)
				}
				for _, hit := range m.buttonHits {
					if hit.action != "confirm" {
						continue
					}
					for _, previous := range original {
						// Include the padded cells, not just the label's center.
						for x := previous.box.x1; x <= previous.box.x2; x++ {
							if hit.box.contains(x, previous.box.y1) {
								t.Fatalf("%s %dx%d repeated click on %s at (%d,%d) confirms:\n%s",
									view, w, h, previous.action, x, previous.box.y1, frame)
							}
						}
					}
				}
				m.HandleEvent(Event{Key: KeyEsc})
			}
		}
	}
}

func TestManagerRejectsFailedChanges(t *testing.T) {
	opts := managerFixture()
	fail := errors.New("store unavailable")
	opts.OnArchive = func(string) (*state.Task, error) { return nil, fail }
	opts.OnRename = func(string, string) (*state.Task, error) { return nil, fail }
	opts.OnDelete = func(string) error { return fail }
	for _, events := range [][]Event{{keyRune('a')}, {keyRune('r'), keyRune('z'), {Key: KeyEnter}}, {keyRune('d'), keyRune('y')}} {
		m := NewManagerModel(opts)
		for _, event := range events {
			m.HandleEvent(event)
		}
		if m.revision != 0 || len(m.tasks) != 4 || m.tasks[0].Status != state.TaskStatusClosed || m.tasks[0].Name != "" || !strings.Contains(stripANSI(m.Render(100, 20)), fail.Error()) {
			t.Fatalf("failed operation changed snapshot: %+v", m.tasks[0])
		}
	}
}
