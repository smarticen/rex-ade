package tui

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/terminal"
)

func TestManagerShowsOnlyTheDistinctPartOfAProjectPath(t *testing.T) {
	roots := []string{"/work/west/app", "/work/east/app", "/work/east/docs"}
	opts := managerFixture()
	opts.Projects = nil
	for i, root := range roots {
		opts.Projects = append(opts.Projects, config.ProjectRecord{Root: root, Key: config.ProjectKey(root)})
		opts.Tasks[i].Root = root
	}
	opts.Tasks[3].Root = roots[2]
	m := NewManagerModel(opts)
	rows := strings.Split(stripANSI(m.Render(110, 26)), "\n")
	for i, want := range []string{filepath.Join("west", "app"), filepath.Join("east", "app"), "docs"} {
		hit := m.rows(true)[i]
		line := terminal.Clip(rows[hit.box.y1-1], hit.box.x2)
		if !strings.Contains(line, want) {
			t.Fatalf("project label %q in %q", want, line)
		}
	}
	if !strings.Contains(stripANSI(m.Render(34, 10)), filepath.Join("east", "app")) {
		t.Fatal("narrow tree hid the distinguishing parent")
	}
	m.HandleEvent(keyRune('/'))
	m.HandleEvent(Event{Kind: EventPaste, Text: "登录"})
	m.HandleEvent(Event{Key: KeyEnter})
	view := stripANSI(m.Render(110, 26))
	if !strings.Contains(view, filepath.Join("east", "app")) || len(m.visibleTasks()) != 1 || m.branches != 1 {
		t.Fatalf("missing stable parent in search:\n%s", view)
	}
}

func TestManagerNarrowDuplicateNamesKeepAStableMarker(t *testing.T) {
	opts := managerFixture()
	for i, base := range []string{"/north", "/south"} {
		root := filepath.Join(base, "shared", "frontend", "same-long-directory", "api")
		opts.Projects[i].Root = root
		opts.Projects[i].Key = config.ProjectKey(root)
		opts.Tasks[i].Root = root
	}
	m := NewManagerModel(opts)
	first, second := opts.Tasks[0].Root, opts.Tasks[1].Root
	label := m.projectLabel(first, "", 12)
	if !strings.HasPrefix(label, "api ") || label == m.projectLabel(second, "", 12) || !strings.Contains(stripANSI(m.Render(34, 10)), label) {
		t.Fatalf("ambiguous compact label %q", label)
	}
	opts.Tasks[0], opts.Tasks[1] = opts.Tasks[1], opts.Tasks[0]
	opts.Projects[0], opts.Projects[1] = opts.Projects[1], opts.Projects[0]
	m.snapshot(opts.Tasks, opts.Projects)
	if m.projectLabel(first, "", 12) != label || m.selectedTask().Root != first {
		t.Fatal("reordered snapshot changed label or selected identity")
	}
}

func TestManagerEmptySearchPreservesHiddenSelectionAcrossRefresh(t *testing.T) {
	for _, tab := range []TreeFocus{FocusTask, FocusProject} {
		opts := managerFixture()
		opts.InitialFocus = tab
		m := NewManagerModel(opts)
		want := m.selection()
		m.HandleEvent(keyRune('/'))
		m.HandleEvent(Event{Kind: EventPaste, Text: "no such record"})
		m.HandleEvent(Event{Key: KeyEnter})
		opts.Tasks[1], opts.Tasks[3] = opts.Tasks[3], opts.Tasks[1]
		opts.Projects = append([]config.ProjectRecord{{Root: "/x", Key: "new"}}, opts.Projects...)
		m.snapshot(opts.Tasks, opts.Projects)
		for _, ev := range []Event{keyRune('d'), keyRune('f'), {Key: KeyEnter}} {
			if _, done := m.HandleEvent(ev); done || m.busy() {
				t.Fatal("invisible row remained actionable")
			}
		}
		m.HandleEvent(Event{Key: KeyEsc})
		if m.selection() != want {
			t.Fatal("clearing search selected a different record")
		}
		m.opts.OnNavigate = func() (Navigation, bool) { return Navigation{Focus: tab, Scope: ScopeAll}, true }
		if !m.navigate() || m.selection() != want {
			t.Fatal("refocusing an open view discarded a still-visible selection")
		}
	}
}

func TestManagerRefreshCannotTurnTwoSelectionsIntoAChangedAction(t *testing.T) {
	opts := managerFixture()
	m := NewManagerModel(opts)
	m.nowFn = func() time.Time { return time.Unix(42, 0) }
	m.Render(110, 26)
	click := clickCenter(m.rows(false)[0].box)
	m.HandleEvent(click)
	opts.Tasks[0].Status = state.TaskStatusActive
	m.snapshot(opts.Tasks, opts.Projects)
	m.Render(110, 26)
	if _, done := m.HandleEvent(click); done {
		t.Fatal("double-click launched a newly changed action")
	}
	if res, done := m.HandleEvent(Event{Key: KeyEnter}); !done || res.TaskStatus != state.TaskStatusActive {
		t.Fatalf("refresh did not expose Focus: %+v", res)
	}
}

func TestProjectIndexTracksActionsAndReplacedRegistrations(t *testing.T) {
	opts := managerFixture()
	opts.InitialFocus = FocusProject
	opts.Tasks[1].Project = opts.Projects[0].Key
	m := NewManagerModel(opts)
	m.HandleEvent(keyRune('p'))
	m.HandleEvent(Event{Key: KeyRight})
	if len(m.current().group.matched) != 2 {
		t.Fatalf("project task count %d", len(m.current().group.matched))
	}
	m.HandleEvent(keyRune('a'))
	info := m.current().group
	if len(info.matched) != 2 || info.matched[0].Status != state.TaskStatusArchived || info.matched[1].Status != state.TaskStatusActive {
		t.Fatal("inline archive did not update membership")
	}
	opts.Projects[0].Root = "/other/app"
	m.snapshot(opts.Tasks, opts.Projects)
	if m.current().group.Registered || m.selectedTask().ID != "auth-refactor" {
		t.Fatal("stale registration was still being browsed")
	}
	for _, g := range m.groups {
		if g.id == identify(&opts.Projects[0]) && len(g.Tasks) > 0 {
			t.Fatal("stale key attached old tasks to a new directory")
		}
	}
}
