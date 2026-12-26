package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/state"
)

func TestNativeRevealKeepsExactIdentityAndOtherFolds(t *testing.T) {
	opts := managerFixture()
	opts.Reveal = "project:proj-empty"
	m := NewManagerModel(opts)
	if p := m.selectedProjectRec(); p == nil || p.Key != "proj-empty" {
		t.Fatal("did not open the selected project")
	}
	m.HandleEvent(keyRune('z'))
	if !m.allFolded() {
		t.Fatal("expected folded projects")
	}
	m.opts.OnNavigate = func() (Navigation, bool) {
		return Navigation{Scope: ScopeAll, Reveal: "task:auth-refactor"}, true
	}
	if !m.navigate() || m.selection().taskID != "auth-refactor" {
		t.Fatal("wrong selection", m.selection())
	}
	if !m.folded[identify(&opts.Projects[1])] || m.folded[identify(&opts.Projects[0])] {
		t.Fatal("revealing a task unfolded another project")
	}
	want := m.selection()
	for _, target := range []string{"", "task:", "task:auth", "task:登录重构", "project:app", "invalid:auth-refactor"} {
		if m.reveal(target) || m.selection() != want {
			t.Fatalf("accepted an inexact native target %q", target)
		}
	}
	// Forgetting a project leaves old task history, but removes its Open action.
	opts.Projects = opts.Projects[:1]
	m = NewManagerModel(opts)
	if !m.statusErr || m.reveal(opts.Reveal) {
		t.Fatal("mistook an inferred parent for the registered project")
	}
}

func TestNativeRevealWaitsForNewReadAndYieldsToInput(t *testing.T) {
	for _, tc := range []string{"new", "removed", "keyboard"} {
		t.Run(tc, func(t *testing.T) {
			opts := managerFixture()
			opts.Tasks = opts.Tasks[:2]
			opts.OnNavigate = func() (Navigation, bool) {
				return Navigation{Scope: ScopeAll, Reveal: "task:live-tab"}, true
			}
			opts.OnRefresh = func() ([]*state.Task, []config.ProjectRecord, bool, error) {
				return opts.Tasks, opts.Projects, true, nil
			}
			m := NewManagerModel(opts)
			stale := m.startRefresh()
			if !m.navigate() || m.pendingReveal == "" {
				t.Fatal("lost request for newly created task")
			}
			m.finishRefresh(<-stale)
			if m.pendingReveal == "" || m.statusErr || !m.refreshRequested {
				t.Fatal("prematurely resolved a request using the older snapshot")
			}
			if tc != "removed" {
				opts.Tasks = sampleTasks()
			}
			next := m.startRefresh()
			m.HandleEvent(Event{Kind: EventResize})
			if tc == "keyboard" {
				m.HandleEvent(Event{Key: KeyDown})
			}
			selection := m.selection()
			m.finishRefresh(<-next)
			if m.pendingReveal != "" {
				t.Fatal("request was not consumed")
			}
			switch tc {
			case "new":
				if m.selection().taskID != "live-tab" || m.statusErr {
					t.Fatal("task not revealed")
				}
			case "removed":
				if !m.statusErr || !strings.Contains(m.statusMsg, "no longer available") {
					t.Fatal("missing stale selection feedback")
				}
			case "keyboard":
				if m.selection() != selection || m.statusErr {
					t.Fatal("late response displaced user selection")
				}
			}
		})
	}
}

func TestNativeNavigationAndRefreshDoNotMoveActionTargets(t *testing.T) {
	opts := managerFixture()
	opts.OnRefresh = func() ([]*state.Task, []config.ProjectRecord, bool, error) {
		return opts.Tasks, opts.Projects, true, nil
	}
	read := false
	opts.OnNavigate = func() (Navigation, bool) {
		read = true
		return Navigation{Scope: ScopeAll, Reveal: "task:live-tab"}, true
	}
	m := NewManagerModel(opts)
	pending := m.startRefresh()
	m.HandleEvent(keyRune('?'))
	before := m.menuActions()
	m.HandleEvent(Event{Key: KeyEnd})
	target := before[m.menuIndex]
	m.finishRefresh(<-pending)
	if !slices.Equal(before, m.menuActions()) || m.menuActions()[m.menuIndex] != target {
		t.Fatal("menu shifted under the cursor")
	}
	if m.navigate() || read {
		t.Fatal("consumed a navigation request in the menu")
	}
	m.HandleEvent(Event{Key: KeyEsc})
	if !m.navigate() || !read || m.selection().taskID != "live-tab" {
		t.Fatal("lost navigation while menu was open")
	}
}

func TestProjectNewTaskRequiresAnExplicitNameAndRegisteredProject(t *testing.T) {
	opts := managerFixture()
	opts.Reveal = "project:proj-app"
	m := NewManagerModel(opts)
	m.HandleEvent(keyRune('n'))
	if !m.busy() || !strings.Contains(stripANSI(m.Render(34, 10)), "New Task   app") {
		t.Fatal("missing project context in name dialog")
	}
	m.HandleEvent(Event{Kind: EventPaste, Text: "   "})
	if _, done := m.HandleEvent(Event{Key: KeyEnter}); done || !m.busy() {
		t.Fatal("created unnamed task")
	}
	m.HandleEvent(Event{Key: KeyEsc})
	if m.busy() || m.selection().project.key != "proj-app" {
		t.Fatal("cancel lost selection")
	}
	m.Render(110, 20)
	m.HandleEvent(clickCenter(findButtonHit(t, m.buttonHits, "new").box))
	m.HandleEvent(Event{Kind: EventPaste, Text: " 键盘导航 "})
	m.HandleEvent(Event{Key: KeyDown})
	if !m.busy() {
		t.Fatal("name entry switched project")
	}
	m.Render(34, 10)
	res, done := m.HandleEvent(clickCenter(findButtonHit(t, m.buttonHits, "create").box))
	want := ManagerResult{Action: ManagerCreateTask, ProjectKey: "proj-app", ProjectRoot: "/Users/dev/app", TaskName: "键盘导航"}
	if !done || res != want {
		t.Fatal(res)
	}
	opts.Projects = nil
	opts.Reveal = ""
	opts.InitialFocus = FocusProject
	m = NewManagerModel(opts)
	m.HandleEvent(keyRune('n'))
	if m.busy() || strings.Contains(stripANSI(m.Render(110, 20)), "New Task") {
		t.Fatal("an inferred heading offered task creation")
	}
}
