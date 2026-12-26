package tui

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/state"
)

func TestManagerLoopFollowsRequestsAndSkipsIdleFrames(t *testing.T) {
	opts := managerFixture()
	opts.InitialFocus = FocusProject
	polls := 0
	opts.OnNavigate = func() (Navigation, bool) {
		polls++
		return Navigation{Focus: FocusTask, Scope: ScopeActive}, polls == 2
	}
	reads := 0
	opts.OnRefresh = func() ([]*state.Task, []config.ProjectRecord, bool, error) {
		reads++
		return sampleTasks(), sampleProjects(), true, nil
	}
	events := make(chan Event, 1)
	poll := make(chan time.Time, 2)
	refresh := make(chan time.Time, 1)
	m := NewManagerModel(opts)
	frames := 0
	result, err := m.loop(events, poll, refresh, func() error {
		frames++
		view := stripANSI(m.Render(110, 24))
		switch frames {
		case 1:
			poll <- time.Time{}
			poll <- time.Time{}
		case 2, 4:
			if !strings.Contains(view, "Refreshing") || !m.refreshing {
				t.Fatalf("unexpected read state at frame %d:\n%s", frames, view)
			}
		case 3:
			refresh <- time.Time{}
		case 5:
			events <- Event{Key: KeyEnter}
		default:
			t.Fatalf("unexpected redraw %d", frames)
		}
		return nil
	})
	if err != nil || result.TaskStatus != state.TaskStatusActive || result.TaskID != "live-tab" || polls != 2 || reads != 2 || frames != 5 {
		t.Fatalf("loop result %+v err=%v reads=%d frames=%d", result, err, reads, frames)
	}
	close(events)
	if result, err := m.loop(events, nil, nil, func() error { return nil }); err != nil || result.Action != ManagerCancel {
		t.Fatalf("EOF result: %+v, %v", result, err)
	}
	writeErr := errors.New("failed draw")
	if _, err := m.loop(nil, nil, nil, func() error { return writeErr }); !errors.Is(err, writeErr) {
		t.Fatalf("missing draw failure: %v", err)
	}
}

func TestInteractivePickersRejectNonTerminalFiles(t *testing.T) {
	in, out, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	defer out.Close()
	if _, err := RunManager(ManagerOptions{In: in, Out: out}); err == nil {
		t.Fatal("manager accepted a pipe")
	}
	if _, err := RunTaskPicker(PickerOptions{In: in, Out: out}); err == nil {
		t.Fatal("picker accepted a pipe")
	}
}

func TestManagerRefreshPreservesIdentityAndConnectionState(t *testing.T) {
	opts := managerFixture()
	opts.Offline = true
	opts.OnRefresh = func() ([]*state.Task, []config.ProjectRecord, bool, error) {
		tasks, projects := sampleTasks(), sampleProjects()
		tasks[0], tasks[1] = tasks[1], tasks[0]
		projects[0], projects[1] = projects[1], projects[0]
		return tasks, projects, true, nil
	}
	m := NewManagerModel(opts)
	m.HandleEvent(Event{Key: KeyDown})
	m.HandleEvent(Event{Key: KeyDown})
	if out := stripANSI(m.Render(110, 20)); !strings.Contains(out, "Offline") {
		t.Fatalf("missing offline state:\n%s", out)
	}
	m.HandleEvent(keyRune('?'))
	m.Render(110, 20)
	m.HandleEvent(clickCenter(findButtonHit(t, m.buttonHits, "refresh").box))
	if !m.refreshRequested {
		t.Fatal("refresh action did not request a read")
	}
	pending := m.startRefresh()
	m.HandleEvent(Event{Key: KeyCtrlR})
	if m.refreshRequested || !m.refreshing {
		t.Fatal("requested a duplicate read")
	}
	m.finishRefresh(<-pending)
	out := stripANSI(m.Render(110, 20))
	if m.offline || strings.Contains(out, "Offline") || strings.Contains(out, "● Rex") || m.selectedTask().ID != "auth-refactor" || m.current().group.Project.Key != "proj-app" || m.selected != 1 {
		t.Fatalf("snapshot reordered the selection or retained stale connection state:\n%s", out)
	}
	now := time.Unix(1, 0)
	m.nowFn = func() time.Time { return now }
	m.HandleEvent(Event{Key: KeyCtrlR})
	if !m.refreshRequested {
		t.Fatal("Ctrl+R did not request a refresh")
	}
	m.finishRefresh(refreshResult{err: errors.New("timeout")})
	if !m.offline || !strings.Contains(stripANSI(m.Render(110, 20)), "Refresh failed: timeout") || len(m.tasks) != 4 || len(m.projects) != 2 {
		t.Fatal("failed refresh lost the snapshot or error")
	}
	now = now.Add(5 * time.Second)
	if !m.expireStatus() || m.expireStatus() {
		t.Fatal("status should expire only once")
	}
}

func TestManagerLateRefreshDoesNotUndoChanges(t *testing.T) {
	opts := managerFixture()
	release := make(chan struct{})
	opts.OnRefresh = func() ([]*state.Task, []config.ProjectRecord, bool, error) {
		<-release
		return sampleTasks(), sampleProjects(), true, nil
	}
	m := NewManagerModel(opts)
	pending := m.startRefresh()
	m.HandleEvent(keyRune('d'))
	m.HandleEvent(keyRune('y'))
	close(release)
	m.finishRefresh(<-pending)
	if len(m.tasks) != 3 || m.refreshing || !m.refreshRequested || m.selectedTask().ID != "auth-refactor" {
		t.Fatal("a stale read resurrected a deleted task")
	}
	pending = m.startRefresh()
	m.HandleEvent(keyRune('r'))
	m.finishRefresh(<-pending)
	if len(m.tasks) != 3 || m.targetID != "auth-refactor" || !m.refreshRequested {
		t.Fatal("refresh altered the target of a pending rename")
	}
}

func TestManagerNavigationRespectsModalState(t *testing.T) {
	opts := managerFixture()
	reads := 0
	opts.OnNavigate = func() (Navigation, bool) {
		reads++
		return Navigation{Focus: FocusTask, Scope: ScopeHere, Root: "/Users/dev/empty"}, reads == 1
	}
	m := NewManagerModel(opts)
	m.HandleEvent(keyRune('r'))
	if m.navigate() || reads != 0 {
		t.Fatal("consumed request during rename")
	}
	m.HandleEvent(Event{Key: KeyEsc})
	m.HandleEvent(keyRune('p'))
	m.HandleEvent(keyRune('f'))
	if m.navigate() || reads != 0 {
		t.Fatal("consumed request during confirmation")
	}
	m.HandleEvent(keyRune('n'))
	m.HandleEvent(keyRune('/'))
	m.HandleEvent(keyRune('a'))
	if !m.navigate() || m.selectedTask() == nil || m.scope != ScopeHere || m.projectRoot != "/Users/dev/empty" || m.mode != modeNormal || m.query != "" || len(m.visibleTasks()) != 1 {
		t.Fatal("refocused layer did not adopt the requested view")
	}
	if m.navigate() || reads != 2 {
		t.Fatal("unchanged request caused a redraw")
	}
}

func TestRootOnlyNavigationRetainsViewAndFilter(t *testing.T) {
	opts := managerFixture()
	opts.ProjectRoot = "/Users/dev/app"
	opts.InitialScope = ScopeHere
	opts.OnNavigate = func() (Navigation, bool) {
		return Navigation{Focus: KeepFocus, Scope: ScopeAll, Root: "/Users/dev/empty"}, true
	}
	m := NewManagerModel(opts)
	m.HandleEvent(keyRune('/'))
	m.HandleEvent(keyRune('a'))
	if !m.navigate() || m.scope != ScopeHere || m.projectRoot != "/Users/dev/empty" || m.query != "a" || m.mode != modeSearch {
		t.Fatalf("root update reset view or search: %v %v %q %v", m.scope, m.projectRoot, m.query, m.mode)
	}
	if m.navigate() {
		t.Fatal("unchanged root forced redraw")
	}
}

func TestRexProjectPriorityChangesWithoutLosingSelectedTask(t *testing.T) {
	opts := managerFixture()
	opts.ProjectRoot = "/Users/dev/app"
	opts.OnNavigate = func() (Navigation, bool) { return Navigation{Focus: KeepFocus, Root: "/Users/dev/empty"}, true }
	m := NewManagerModel(opts)
	if m.groups[0].Project.Root != opts.ProjectRoot || m.selectedTask() == nil || m.selectedTask().ID != "auth-refactor" {
		t.Fatal("the current project should open first")
	}
	old := m.selection()
	if !m.navigate() || m.groups[0].Project.Root != "/Users/dev/empty" || m.selection() != old {
		t.Fatal("current directory change moved the selected task")
	}
	m.snapshot(opts.Tasks, opts.Projects)
	if m.groups[0].Project.Root != "/Users/dev/empty" || m.selection() != old {
		t.Fatal("refresh lost the new project order")
	}
}
