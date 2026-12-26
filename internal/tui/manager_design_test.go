package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/terminal"
)

// Several tasks can be closed by a single Rex refresh. Reproduce the
// resulting repetitions without importing anyone's registry or chat IDs.
func closedHistory(n int) ManagerOptions {
	opts := managerFixture()
	opts.Tasks = nil
	opts.Projects = nil
	now := time.Date(2026, 12, 26, 12, 13, 0, 0, time.Local)
	for i := 0; i < n; i++ {
		at := now.AddDate(0, 0, -i/8)
		id := fmt.Sprintf("window-01a20000-eeee-0000-ffff-%012x", i)
		t := &state.Task{ID: id, Root: "/dev/sample-components", Status: state.TaskStatusClosed, UpdatedAt: at, ClosedAt: at,
			Layout: state.TaskLayout{ShowBoard: true},
			Panes: []state.TaskPane{{Lead: true, Alias: "@lead", Harness: "codex", AgentSessionID: "main"},
				{Alias: "@reviewer", Harness: "claude", AgentSessionID: "review"},
				{Alias: "@dev", Harness: "codex"}}}
		if i == 0 {
			t.Name = "window-12345678-1111-2222-3333-444444444444"
		}
		opts.Tasks = append(opts.Tasks, t)
	}
	return opts
}

func TestGroupedHistoryIsScannableAndUnambiguous(t *testing.T) {
	opts := closedHistory(15)
	for _, size := range [][2]int{{142, 36}, {110, 24}} {
		w, h := size[0], size[1]
		m := NewManagerModel(opts)
		m.nowFn = func() time.Time { return opts.Tasks[0].UpdatedAt }
		output := terminal.StripANSI(m.Render(w, h))
		if strings.Contains(output, "window-") || strings.Count(output, "▾ sample-components") != 1 || len(m.rows(false)) != 15 || strings.Count(output, "Closed") != 1 {
			t.Fatalf("%dx%d repeated metadata or missing rows:\n%s", w, h, output)
		}
		seen := map[string]bool{}
		lines := strings.Split(output, "\n")
		for i, hit := range m.rows(false) {
			row := terminal.Clip(lines[hit.box.y1-1], hit.box.x2)
			tag := m.tags[m.nodes[hit.index].task]
			if hit.box.y1 != hit.box.y2 || strings.Contains(row, "sample-components") || tag == "" || !strings.Contains(row, tag) || seen[tag] {
				t.Fatalf("ambiguous history row %q (%+v)", row, hit)
			}
			seen[tag] = true
			m.HandleEvent(clickCenter(hit.box))
			if m.selectedTask().ID != opts.Tasks[i].ID {
				t.Fatal("visible name used as identifier")
			}
		}
		if !strings.Contains(output, "2/3 linked") || !strings.Contains(output, "Board 16%") {
			t.Fatal(output)
		}
		m.HandleEvent(Event{Key: KeyRight})
		if got := terminal.StripANSI(m.Render(w, h)); !strings.Contains(got, opts.Tasks[14].ID) {
			t.Fatalf("full ID missing from Details\n%s", got)
		}
	}
}

func TestPreviewRowsAndWindowMapOpenTheCorrespondingPane(t *testing.T) {
	opts := closedHistory(1)
	m := NewManagerModel(opts)
	body := m.Render(124, 31)
	checkHitMap(t, m.hitMap, 124, 31, body)
	hits := append([]previewHit{}, m.previewHits...)
	if len(hits) < 6 {
		t.Fatalf("missing split map in\n%s", stripANSI(body))
	}
	for _, hit := range hits {
		if _, done := m.HandleEvent(clickCenter(hit.box)); done || !m.details {
			t.Fatal("preview launched a task")
		}
		detail := stripANSI(m.Render(124, 31))
		if alias := opts.Tasks[0].Panes[hit.pane-1].Alias; !strings.Contains(detail, "› "+alias) {
			t.Fatalf("wrong detail for %v:\n%s", hit, detail)
		}
		m.HandleEvent(Event{Key: KeyLeft})
		m.Render(124, 31)
	}
	m.restore.KeepShell = true
	m.Render(124, 31)
	if len(m.previewHits) != 3 {
		t.Fatal("diagram claimed a specific split for an undetermined shell")
	}
	m.Render(32, 8)
	if len(m.previewHits) > 0 {
		t.Fatal("narrow preview retained old split targets")
	}
}

func TestProjectPreviewSelectsExactlyOneTask(t *testing.T) {
	opts := managerFixture()
	opts.InitialFocus = FocusProject
	m := NewManagerModel(opts)
	m.HandleEvent(keyRune('p'))
	m.Render(104, 25)
	if len(m.previewHits) < 2 {
		t.Fatalf("missing recent tasks: %+v", m.previewHits)
	}
	hit := m.previewHits[1]
	if _, done := m.HandleEvent(clickCenter(hit.box)); done || m.selectedTask() == nil || m.selectedTask().ID != hit.taskID {
		t.Fatal("recent task did not drill down safely")
	}
	m.HandleEvent(Event{Key: KeyLeft})
	if m.selectedProjectRec() == nil || m.selectedProjectRec().Key != "proj-app" {
		t.Fatal("project context lost")
	}
}

func TestActionMenuUsesCurrentSelectionAndDefersRefresh(t *testing.T) {
	m := NewManagerModel(managerFixture())
	m.HandleEvent(Event{Key: KeyDown})
	m.HandleEvent(Event{Key: KeyDown})
	id := m.selectedTask().ID
	m.HandleEvent(keyRune('?'))
	m.Render(80, 22)
	if !m.busy() || len(m.rowHits)+len(m.auxHits)+len(m.previewHits) != 0 {
		t.Fatal("actions left background active")
	}
	m.finishRefresh(refreshResult{tasks: sampleTasks()[2:], online: true})
	if m.selectedTask().ID != id || !m.refreshRequested {
		t.Fatal("refresh replaced the selected task")
	}
	m.HandleEvent(Event{Kind: EventPaste, Text: "ady"})
	m.HandleEvent(Event{Key: KeyEsc})
	if m.busy() || m.revision != 0 {
		t.Fatal("dismissal performed action")
	}
	m.HandleEvent(keyRune('?'))
	m.HandleEvent(Event{Key: KeyEnd})
	m.HandleEvent(Event{Key: KeyUp})
	m.HandleEvent(Event{Key: KeyEnter})
	if m.busy() || m.selectedTask().ID != id || m.selectedTask().Status != state.TaskStatusArchived {
		t.Fatal("menu archived a different task")
	}
	m.HandleEvent(keyRune('?'))
	m.HandleEvent(Event{Key: KeyHome})
	if res, done := m.HandleEvent(Event{Key: KeyEnter}); !done || res.TaskID != id || res.Action != ManagerResume {
		t.Fatalf("menu launch %+v %v", res, done)
	}
}

func TestMenuDoublePressCannotDeleteOrForget(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	for _, tab := range []TreeFocus{FocusTask, FocusProject} {
		opts := managerFixture()
		opts.InitialFocus = tab
		for _, w := range []int{13, 20, 34, 48, 63, 84, 120} {
			for h := 3; h <= 24; h++ {
				m := NewManagerModel(opts)
				m.HandleEvent(keyRune('?'))
				m.HandleEvent(Event{Key: KeyEnd})
				m.Render(w, h)
				action := "delete"
				if tab == FocusProject {
					action = "forget"
				}
				hit := findButtonHit(t, m.buttonHits, action)
				ev := clickCenter(hit.box)
				m.HandleEvent(ev)
				frame := m.Render(w, h)
				if m.mode != modeConfirmDelete && m.mode != modeConfirmForget {
					t.Fatalf("%dx%d missing confirmation\n%s", w, h, frame)
				}
				for _, b := range m.buttonHits {
					if b.action == "confirm" && b.box.y1 == hit.box.y1 {
						t.Fatalf("%dx%d overlapping menu and confirmation", w, h)
					}
				}
				m.HandleEvent(ev)
				if m.revision != 0 {
					t.Fatalf("%dx%d double press deleted selection", w, h)
				}
			}
		}
	}
}

func BenchmarkManagerHistoryScroll(b *testing.B) {
	for _, n := range []int{15, 5000} {
		m := NewManagerModel(closedHistory(n))
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if m.selected == len(m.nodes)-1 {
					m.move(KeyHome)
				} else {
					m.move(KeyDown)
				}
				m.Render(142, 36)
			}
		})
	}
}

func TestTreeHistoryFitsAndKeepsSelectionWithParent(t *testing.T) {
	opts := closedHistory(15)
	for i, task := range opts.Tasks {
		task.Root = fmt.Sprintf("/dev/area-%d", i/3)
		task.CreatedAt = task.UpdatedAt.Add(-time.Duration(i+1) * time.Minute)
	}
	for _, size := range [][2]int{{20, 8}, {34, 10}, {80, 20}, {110, 24}, {142, 36}} {
		w, h := size[0], size[1]
		m := NewManagerModel(opts)
		view := stripANSI(m.Render(w, h))
		if w >= 110 && (len(m.rows(true)) != 5 || len(m.rows(false)) != 15 || strings.Contains(view, "Updated")) {
			t.Fatalf("history repeated timestamps or did not fit %d×%d\n%s", w, h, view)
		}
		m.HandleEvent(Event{Key: KeyHome})
		for _, key := range []KeyKind{KeyDown, KeyUp} {
			for range len(m.nodes) {
				view = stripANSI(m.Render(w, h))
				parent, selected := false, false
				for _, hit := range m.rowHits {
					if hit.index == m.current().group.header {
						parent = true
					}
					if hit.index == m.selected {
						selected = true
						if !parent && len(m.rowHits) > 1 {
							t.Fatalf("lost project at %d×%d, selected %d\n%s", w, h, m.selected, view)
						}
					}
				}
				if !selected {
					t.Fatalf("selection hidden at %d×%d, selected %d\n%s", w, h, m.selected, view)
				}
				m.HandleEvent(Event{Key: key})
			}
		}
		before := m.rowHits[0].box.y1
		m.HandleEvent(keyRune('z'))
		m.Render(w, h)
		if m.rowHits[0].box.y1 != before || !m.allFolded() || len(m.nodes) != 5 {
			t.Fatalf("fold moved the tree at %d×%d", w, h)
		}
	}
}

func TestCollapsedProjectRetainsClickableFilteredPreview(t *testing.T) {
	m := NewManagerModel(managerFixture())
	m.HandleEvent(keyRune('/'))
	m.HandleEvent(Event{Kind: EventPaste, Text: "登录"})
	m.HandleEvent(Event{Key: KeyEnter})
	m.parent()
	m.HandleEvent(keyRune('?'))
	if !strings.Contains(stripANSI(m.Render(100, 22)), "Space") {
		t.Fatal("missing toggle shortcut")
	}
	m.HandleEvent(keyRune(' '))
	view := stripANSI(m.Render(100, 22))
	if m.busy() || !m.allFolded() || len(m.previewHits) != 1 || m.previewHits[0].taskID != "auth-refactor" {
		t.Fatal(view)
	}
	if _, done := m.HandleEvent(clickCenter(m.previewHits[0].box)); done || m.selectedTask() == nil || m.selectedTask().ID != "auth-refactor" || m.query != "登录" {
		t.Fatal("recent task click did not reveal its matching tree row")
	}
	m.HandleEvent(keyRune('d'))
	if view = stripANSI(m.Render(100, 22)); !strings.Contains(view, "app / 登录重构") {
		t.Fatalf("dialog lost project context\n%s", view)
	}
}

func TestFilterAndSearchRetainVisibleTreeIdentity(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "xterm-256color")
	m := NewManagerModel(managerFixture())
	m.HandleEvent(keyRune('4'))
	selected := m.selection()
	m.HandleEvent(keyRune('3'))
	if m.selection() != selected {
		t.Fatal("returning to all lost the active task")
	}
	m.HandleEvent(keyRune('/'))
	m.HandleEvent(Event{Kind: EventPaste, Text: "登录"})
	styled := m.Render(105, 25)
	if !strings.Contains(styled, terminal.SearchMatch+"登录") {
		t.Fatalf("missing visible match:\n%s", styled)
	}
	t.Setenv("NO_COLOR", "1")
	if stripANSI(styled) != m.Render(105, 25) {
		t.Fatal("highlight moved the selection or changed content")
	}
	m.HandleEvent(Event{Key: KeyEnter})
	m.Render(105, 25)
	before := findButtonHit(t, m.auxHits, "scope")
	m.HandleEvent(keyRune('z'))
	m.Render(105, 25)
	if after := findButtonHit(t, m.auxHits, "scope"); before != after {
		t.Fatalf("filter targets moved from %+v to %+v", before, m.auxHits)
	}
}

func TestNarrowHistoryPreservesMinuteAndDuplicateHint(t *testing.T) {
	opts := closedHistory(3)
	opts.Tasks[2].CreatedAt = opts.Tasks[2].UpdatedAt.Add(-time.Minute)
	m := NewManagerModel(opts)
	for _, width := range []int{18, 20, 24, 34, 80, 110} {
		view := stripANSI(m.Render(width, 20))
		lines := strings.Split(view, "\n")
		if len(m.rows(false)) != 3 {
			t.Fatalf("%d: missing task\n%s", width, view)
		}
		for i, row := range m.rows(false) {
			line := terminal.Clip(lines[row.box.y1-1], row.box.x2)
			clock := "12:13"
			if i == 2 {
				clock = "12:12"
			}
			if !strings.Contains(line, clock) || !strings.Contains(line, m.tags[m.nodes[row.index].task]) {
				t.Fatalf("%d: lost time or ID hint on %q", width, line)
			}
		}
	}
}
