package tui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/terminal"
)

var stripANSI = terminal.StripANSI
var displayWidth = terminal.Width

func sampleProjects() []config.ProjectRecord {
	return []config.ProjectRecord{
		{Key: "proj-app", Root: "/Users/dev/app", Repos: []string{"backend", "frontend"}, SessionLabel: "app"},
		{Key: "proj-empty", Root: "/Users/dev/empty", Repos: nil, SessionLabel: "empty"},
	}
}

func clickAt(x, y int) Event {
	return Event{Kind: EventMouse, Mouse: MouseLeftPress, MouseX: x, MouseY: y}
}

func keyRune(r rune) Event {
	return Event{Kind: EventKey, Key: KeyRune, Rune: r}
}

func clickCenter(b rect) Event {
	return clickAt(b.x1+(b.x2-b.x1)/2, b.y1)
}

func (m *ManagerModel) rows(heading bool) []hitRow {
	var rows []hitRow
	for _, h := range m.rowHits {
		if h.id.heading == heading {
			rows = append(rows, h)
		}
	}
	return rows
}

func (m *ManagerModel) visibleTasks() []*state.Task {
	var rows []*state.Task
	for _, r := range m.nodes {
		if r.task != nil {
			rows = append(rows, r.task)
		}
	}
	return rows
}

func rowFor(t *testing.T, m *ManagerModel, id string) hitRow {
	t.Helper()
	for _, h := range m.rowHits {
		if !h.id.heading && h.id.taskID == id || h.id.heading && h.id.project.key == id {
			return h
		}
	}
	t.Fatalf("no row for %q in %+v", id, m.rowHits)
	return hitRow{}
}

func findButtonHit(t *testing.T, hits []hitButton, action string) hitButton {
	t.Helper()
	for _, h := range hits {
		if h.action == action {
			return h
		}
	}
	t.Fatalf("no button hit for action %q in %+v", action, hits)
	return hitButton{}
}

func assertHitCovers(t *testing.T, plain string, box rect, want string) {
	t.Helper()
	runes := []rune(plain)
	if box.y1 < 1 || box.y1 > len(runes) {
		t.Fatalf("hit box %+v row out of plain line range (%d rows)", box, len(runes))
	}
	// All header/footer text is ASCII except the title glyph, which is width 1.
	if box.x1 < 1 || box.x2 > len(runes) || box.x1 > box.x2 {
		t.Fatalf("hit box %+v out of plain line range (%d cols): %q", box, len(runes), plain)
	}
	seg := strings.TrimSpace(string(runes[box.x1-1 : box.x2]))
	if strings.Join(strings.Fields(seg), " ") != want {
		t.Fatalf("hit box %+v covers %q, want %q (line %q)", box, seg, want, plain)
	}
}

// Compile-time check that the exported entry point has the required signature.
var _ func(ManagerOptions) (ManagerResult, error) = RunManager

func TestManagerOneTreeClickAndKeyboard(t *testing.T) {
	m := NewManagerModel(managerFixture())
	view := stripANSI(m.Render(110, 28))
	if !strings.Contains(view, "All tasks ▾") || strings.Contains(view, "Linked") || !strings.Contains(view, "▾ app") ||
		!strings.Contains(view, "登录重构") || len(m.rows(true)) != 3 || len(m.rows(false)) != 4 {
		t.Fatalf("expected all parents and children together: %s", view)
	}
	p := rowFor(t, m, "proj-app")
	child := rowFor(t, m, "auth-refactor")
	if p.index+1 != child.index {
		t.Fatal("child is not under parent")
	}
	m.HandleEvent(clickCenter(child.box))
	m.HandleEvent(keyRune('p'))
	if m.selected != p.index || len(m.nodes) != 7 {
		t.Fatal("p did not select parent in place")
	}
	m.HandleEvent(keyRune('t'))
	if m.selected != child.index {
		t.Fatal("t did not enter first task")
	}
	m.HandleEvent(Event{Key: KeyLeft})
	m.HandleEvent(Event{Key: KeyLeft})
	if len(m.nodes) != 5 || !m.folds()[p.id.project] || m.selected != p.index {
		t.Fatal("left did not fold project")
	}
	m.Render(110, 28)
	m.HandleEvent(clickAt(p.foldEnd, p.box.y1))
	if len(m.nodes) != 7 || m.selected != p.index || m.folds()[p.id.project] {
		t.Fatal("disclosure did not expand")
	}
	m.HandleEvent(Event{Key: KeyRight})
	if m.selectedTask().ID != "auth-refactor" {
		t.Fatal("right did not enter first child")
	}
	m.HandleEvent(keyRune(' '))
	if !m.folds()[p.id.project] || m.selected != p.index {
		t.Fatal("space did not fold current branch")
	}
	m.HandleEvent(keyRune('/'))
	m.HandleEvent(keyRune('p'))
	if m.query != "p" || m.mode != modeSearch {
		t.Fatal("shortcut leaked out of search")
	}
	m.HandleEvent(Event{Key: KeyEsc})
	if !m.folds()[p.id.project] {
		t.Fatal("search discarded fold state")
	}
}

func TestTreeExpandAllAndLegacyFocus(t *testing.T) {
	for _, entry := range []TreeFocus{FocusTask, FocusProject} {
		opts := managerFixture()
		opts.InitialFocus = entry
		m := NewManagerModel(opts)
		if (m.selectedProjectRec() != nil) != (entry == FocusProject) {
			t.Fatal("wrong initial focus")
		}
		m.Render(130, 28)
		m.HandleEvent(keyRune('?'))
		m.Render(130, 28)
		m.HandleEvent(clickCenter(findButtonHit(t, m.buttonHits, "fold-all").box))
		if !m.allFolded() || len(m.nodes) != 3 || m.selectedProjectRec() == nil {
			t.Fatal("fold all lost parent")
		}
		m.HandleEvent(keyRune('z'))
		if m.allFolded() || len(m.nodes) != 7 {
			t.Fatal("expand all failed")
		}
		m.HandleEvent(keyRune('p'))
		if m.selectedProjectRec().Key != "proj-app" {
			t.Fatal("p did not reach next parent")
		}
	}
}

func TestManagerTaskActiveScopeAndScopes(t *testing.T) {
	m := NewManagerModel(ManagerOptions{
		Tasks:        sampleTasks(),
		Projects:     sampleProjects(),
		ProjectRoot:  "/Users/dev/app",
		InitialFocus: FocusTask,
		InitialScope: ScopeClosed,
	})
	m.Render(130, 28)
	m.HandleEvent(clickCenter(findButtonHit(t, m.auxHits, "scope").box))
	out := m.Render(130, 28)
	if len(m.scopeHits) != 4 {
		t.Fatalf("expected 4 filter choices (Closed, This folder, All tasks, Active), got %d", len(m.scopeHits))
	}
	wantScopes := []Scope{ScopeClosed, ScopeHere, ScopeAll, ScopeActive}
	for i, want := range wantScopes {
		if m.scopeHits[i].scope != want {
			t.Fatalf("filter row %d = %v, want %v", i, m.scopeHits[i].scope, want)
		}
	}
	plainHeader := stripANSI(strings.Split(out, "\n")[m.scopeHits[3].box.y1-1])
	assertHitCovers(t, plainHeader, m.scopeHits[3].box, "Active (1) 4")
	if !strings.Contains(stripANSI(out), "› Closed (2) ✓") {
		t.Fatal("closed scope missing")
	}
	if !strings.Contains(stripANSI(out), "All tasks (4)") {
		t.Fatal("wrong closed count")
	}

	// Key 4 selects the Active scope and shows only active tasks.
	m.HandleEvent(keyRune('4'))
	if m.scope != ScopeActive {
		t.Fatalf("key 4 should select ScopeActive, got %v", m.scope)
	}
	active := m.Render(130, 28)
	if !strings.Contains(stripANSI(active), "Active ▾") || m.scopeCounts[m.scope] != 1 {
		t.Fatal("active scope and count missing")
	}
	vis := m.visibleTasks()
	if len(vis) != 1 || vis[0].ID != "live-tab" {
		t.Fatalf("expected only live-tab in Active scope, got %+v", vis)
	}

	// Keys 1/2/3 keep their original meanings.
	m.HandleEvent(keyRune('1'))
	if m.scope != ScopeClosed {
		t.Fatalf("key 1 should select ScopeClosed, got %v", m.scope)
	}
	m.HandleEvent(keyRune('2'))
	if m.scope != ScopeHere {
		t.Fatalf("key 2 should select ScopeHere, got %v", m.scope)
	}
	m.HandleEvent(keyRune('3'))
	if m.scope != ScopeAll || len(m.visibleTasks()) != 4 {
		t.Fatalf("key 3 should select ScopeAll with 4 tasks, scope=%v count=%d", m.scope, len(m.visibleTasks()))
	}

	// Tab cycles through all 4 scopes: All -> Active -> Closed ...
	m.HandleEvent(Event{Kind: EventKey, Key: KeyTab})
	if m.scope != ScopeActive {
		t.Fatalf("Tab from All should move to Active, got %v", m.scope)
	}
	m.HandleEvent(Event{Kind: EventKey, Key: KeyTab})
	if m.scope != ScopeClosed {
		t.Fatalf("Tab from Active should wrap to Closed, got %v", m.scope)
	}
	m.HandleEvent(Event{Kind: EventKey, Key: KeyShiftTab})
	if m.scope != ScopeActive {
		t.Fatalf("Shift+Tab from Closed should wrap to Active, got %v", m.scope)
	}

	m.HandleEvent(keyRune('s'))
	m.Render(130, 28)
	m.HandleEvent(clickCenter(m.scopeHits[3].box))
	if m.scope != ScopeActive || len(m.visibleTasks()) != 1 {
		t.Fatalf("clicking Active should select ScopeActive with 1 task, scope=%v count=%d", m.scope, len(m.visibleTasks()))
	}

	m.HandleEvent(keyRune('s'))
	m.Render(130, 28)
	m.HandleEvent(clickCenter(m.scopeHits[2].box))
	if m.scope != ScopeAll || len(m.visibleTasks()) != 4 {
		t.Fatalf("clicking All should select ScopeAll, scope=%v count=%d", m.scope, len(m.visibleTasks()))
	}
}

func TestManagerProjectRowClickAndDoubleClickOpen(t *testing.T) {
	now := time.Date(2026, 12, 25, 18, 0, 0, 0, time.UTC)
	m := NewManagerModel(ManagerOptions{
		Tasks:        sampleTasks(),
		Projects:     sampleProjects(),
		ProjectRoot:  "/Users/dev/app",
		InitialFocus: FocusProject,
	})
	m.nowFn = func() time.Time { return now }
	m.Render(110, 28)
	if len(m.rows(true)) != 2 {
		t.Fatalf("expected 2 project rows, got %d", len(m.rows(true)))
	}
	row0 := m.rows(true)[0]
	row1 := m.rows(true)[1]
	if row0.id.project.key != "proj-app" || row1.id.project.key != "proj-empty" {
		t.Fatalf("unexpected project row order: %+v %+v", row0, row1)
	}

	// Single click row 1 selects it without exiting.
	res, done := m.HandleEvent(clickCenter(row1.box))
	if done || m.selected != row1.index {
		t.Fatalf("single click row 1 should select without exit, selected=%d done=%v res=%+v", m.selected, done, res)
	}

	// Single click row 0 selects it...
	now = now.Add(time.Second)
	res, done = m.HandleEvent(clickCenter(row0.box))
	if done || m.selected != row0.index {
		t.Fatalf("single click row 0 should select, selected=%d done=%v res=%+v", m.selected, done, res)
	}

	// ...and a second click within 450ms opens it.
	now = now.Add(200 * time.Millisecond)
	res, done = m.HandleEvent(clickCenter(row0.box))
	want := ManagerResult{Action: ManagerOpenProject, ProjectKey: "proj-app", ProjectRoot: "/Users/dev/app"}
	if !done || res != want {
		t.Fatalf("double-click row 0 should open project, got %+v done=%v want %+v", res, done, want)
	}

	// A slow second click does NOT open (treated as a fresh single click).
	now = now.Add(time.Second)
	res, done = m.HandleEvent(clickCenter(row0.box))
	if done {
		t.Fatalf("slow second click should not open, got %+v", res)
	}
	now = now.Add(time.Second)
	res, done = m.HandleEvent(clickCenter(row0.box))
	if done {
		t.Fatalf("slow third click should not open, got %+v", res)
	}

	// Mouse wheel traverses parent and child rows.
	m.HandleEvent(Event{Kind: EventMouse, Mouse: MouseWheelDown})
	if m.selected != row0.index+1 {
		t.Fatalf("wheel down should select row 1, got %d", m.selected)
	}
	m.HandleEvent(Event{Kind: EventMouse, Mouse: MouseWheelUp})
	if m.selected != row0.index {
		t.Fatalf("wheel up should select row 0, got %d", m.selected)
	}

	// Keyboard Enter and O also open the selected project.
	res, done = m.HandleEvent(Event{Kind: EventKey, Key: KeyEnter})
	if !done || res != want {
		t.Fatalf("Enter should open selected project, got %+v done=%v", res, done)
	}
	res, done = m.HandleEvent(keyRune('o'))
	if !done || res != want {
		t.Fatalf("o should open selected project, got %+v done=%v", res, done)
	}
}

func TestManagerProjectForgetConfirm(t *testing.T) {
	var forgotten []string
	m := NewManagerModel(ManagerOptions{
		Tasks:        sampleTasks(),
		Projects:     sampleProjects(),
		ProjectRoot:  "/Users/dev/app",
		InitialFocus: FocusProject,
		OnForget: func(key string) error {
			forgotten = append(forgotten, key)
			return nil
		},
	})
	m.Render(110, 28)

	// Select the empty project and press f, then cancel with n.
	m.HandleEvent(clickCenter(rowFor(t, m, "proj-empty").box))
	m.HandleEvent(keyRune('f'))
	if m.mode != modeConfirmForget {
		t.Fatalf("f should enter forget confirmation, mode=%v", m.mode)
	}
	plain := stripANSI(m.Render(110, 28))
	if !strings.Contains(plain, `Forget project "empty"`) {
		t.Fatalf("expected forget confirmation prompt, got:\n%s", plain)
	}
	m.HandleEvent(keyRune('n'))
	if m.mode != modeNormal || len(forgotten) != 0 || len(m.projects) != 2 {
		t.Fatalf("n should cancel forget, mode=%v forgotten=%v projects=%d", m.mode, forgotten, len(m.projects))
	}

	// Forget via keyboard confirm (y) removes the row and stays on Projects.
	m.HandleEvent(keyRune('f'))
	res, done := m.HandleEvent(keyRune('y'))
	if done || res != (ManagerResult{}) {
		t.Fatalf("forget confirm should keep TUI open, got %+v done=%v", res, done)
	}
	if len(forgotten) != 1 || forgotten[0] != "proj-empty" {
		t.Fatalf("expected OnForget(proj-empty), got %v", forgotten)
	}
	if len(m.projects) != 1 || m.projects[0].Key != "proj-app" {
		t.Fatalf("expected proj-empty removed, got %+v", m.projects)
	}
	if m.selectedProjectRec() == nil || m.current().group.Registered {
		t.Fatal("forgotten project retained registration actions")
	}
	plain = stripANSI(m.Render(110, 28))
	if strings.Contains(plain, "Forget project") || !strings.Contains(plain, "Forgot empty") {
		t.Fatalf("expected success status after forget, got:\n%s", plain)
	}

	// Old tasks stay under their parent without granting Open or Forget.
	if m.selectedProjectRec().Root != "/Users/dev/empty" {
		t.Fatal("lost history")
	}
	for _, a := range m.actions() {
		if a.name == "open" || a.name == "forget" {
			t.Fatal("historical group offered a registration action")
		}
	}
	m.HandleEvent(clickCenter(rowFor(t, m, "proj-app").box))
	m.Render(110, 28)
	// Forget via the action menu, cancelled with Esc.
	m.HandleEvent(clickCenter(findButtonHit(t, m.buttonHits, "more").box))
	m.Render(110, 28)
	hit := findButtonHit(t, m.buttonHits, "forget")
	m.HandleEvent(clickCenter(hit.box))
	if m.mode != modeConfirmForget {
		t.Fatalf("clicking Forget should enter confirmation, mode=%v", m.mode)
	}
	m.HandleEvent(Event{Kind: EventKey, Key: KeyEsc})
	if m.mode != modeNormal || len(m.projects) != 1 {
		t.Fatalf("Esc should cancel forget, mode=%v projects=%d", m.mode, len(m.projects))
	}

	// Forget callback error keeps the row.
	errM := NewManagerModel(ManagerOptions{
		Projects:     sampleProjects(),
		InitialFocus: FocusProject, InitialScope: ScopeAll,
		OnForget: func(key string) error { return errors.New("boom") },
	})
	errM.Render(110, 28)
	errM.HandleEvent(keyRune('f'))
	errM.HandleEvent(keyRune('y'))
	if len(errM.projects) != 2 {
		t.Fatalf("failed forget should keep row, projects=%d", len(errM.projects))
	}
	if plain := stripANSI(errM.Render(110, 28)); !strings.Contains(plain, "Forget failed: boom") {
		t.Fatalf("expected forget error status, got:\n%s", plain)
	}
}

func TestManagerTaskRenameArchiveDelete(t *testing.T) {
	var renamedTo, archivedID, deletedID string
	m := NewManagerModel(ManagerOptions{
		Tasks:        sampleTasks(),
		Projects:     sampleProjects(),
		ProjectRoot:  "/Users/dev/app",
		InitialFocus: FocusTask,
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
	m.Render(110, 28)
	if len(m.rows(false)) != 2 {
		t.Fatalf("expected 2 closed task rows, got %d", len(m.rowHits))
	}
	// Select the second closed task (auth-refactor, under /Users/dev/app).
	m.HandleEvent(clickCenter(rowFor(t, m, "auth-refactor").box))
	if m.selectedTask() == nil || m.selectedTask().ID != "auth-refactor" {
		t.Fatalf("expected auth-refactor selected, got %+v", m.selectedTask())
	}

	// Rename inline: r + suffix + Enter.
	m.HandleEvent(keyRune('r'))
	if m.mode != modeRename {
		t.Fatalf("r should enter rename mode, mode=%v", m.mode)
	}
	m.HandleEvent(keyRune('2'))
	m.HandleEvent(Event{Kind: EventKey, Key: KeyEnter})
	if renamedTo != "auth-refactor:登录重构2" {
		t.Fatalf("unexpected rename callback: %q", renamedTo)
	}

	// Archive inline: a.
	m.HandleEvent(keyRune('a'))
	if archivedID != "auth-refactor" {
		t.Fatalf("unexpected archive callback: %q", archivedID)
	}

	// After archiving auth-refactor it leaves the Closed scope; switch to All,
	// select auth-refactor again, then delete inline: d + y.
	m.HandleEvent(keyRune('3'))
	m.Render(110, 28)
	var target rect
	foundTarget := false
	for _, h := range m.rowHits {
		if h.id.taskID == "auth-refactor" {
			target = h.box
			foundTarget = true
		}
	}
	if !foundTarget {
		t.Fatalf("archive should keep auth-refactor visible in All scope, hits=%+v", m.rowHits)
	}
	m.HandleEvent(clickCenter(target))
	m.HandleEvent(keyRune('d'))
	if m.mode != modeConfirmDelete {
		t.Fatalf("d should enter delete confirmation, mode=%v", m.mode)
	}
	m.HandleEvent(keyRune('y'))
	if deletedID != "auth-refactor" {
		t.Fatalf("unexpected delete callback: %q", deletedID)
	}
	if len(m.tasks) != 3 {
		t.Fatalf("expected task removed from list, got %d tasks", len(m.tasks))
	}
	// Back to Closed scope for the button checks below.
	m.HandleEvent(keyRune('1'))
	m.Render(110, 28)

	// Contextual commands are reachable from the same Actions menu.
	m.HandleEvent(clickCenter(findButtonHit(t, m.buttonHits, "more").box))
	m.Render(110, 28)
	renameHit := findButtonHit(t, m.buttonHits, "rename")
	m.HandleEvent(clickCenter(renameHit.box))
	if m.mode != modeRename {
		t.Fatalf("clicking Rename should enter rename mode, mode=%v", m.mode)
	}
	m.HandleEvent(Event{Kind: EventKey, Key: KeyEsc})
	m.Render(110, 28)
	m.HandleEvent(clickCenter(findButtonHit(t, m.buttonHits, "more").box))
	m.Render(110, 28)
	deleteHit := findButtonHit(t, m.buttonHits, "delete")
	m.HandleEvent(clickCenter(deleteHit.box))
	if m.mode != modeConfirmDelete {
		t.Fatalf("clicking Delete should enter delete confirmation, mode=%v", m.mode)
	}
	m.HandleEvent(Event{Kind: EventKey, Key: KeyEsc})
}

func TestManagerTasksFooterMouseHitTesting(t *testing.T) {
	m := NewManagerModel(ManagerOptions{
		Tasks:        sampleTasks(),
		Projects:     sampleProjects(),
		ProjectRoot:  "/Users/dev/empty",
		InitialFocus: FocusTask,
		InitialScope: ScopeClosed,
	})
	out := m.Render(110, 28)
	rows := strings.Split(out, "\n")
	plainFooter := stripANSI(rows[m.buttonHits[0].box.y1-1])
	if len(m.buttonHits) != 2 || strings.Contains(plainFooter, "Fresh") || strings.Contains(plainFooter, "Rename") {
		t.Fatalf("expected primary action, Details and Actions, got %q", plainFooter)
	}
	assertHitCovers(t, plainFooter, findButtonHit(t, m.buttonHits, "resume").box, "↵ Resume")
	assertHitCovers(t, plainFooter, findButtonHit(t, m.auxHits, "details").box, "→ Details")
	assertHitCovers(t, plainFooter, findButtonHit(t, m.buttonHits, "more").box, "? Actions")

	// Traverse the second project's heading and then select auth-refactor.
	m.HandleEvent(Event{Key: KeyDown})
	m.HandleEvent(Event{Key: KeyDown})
	if m.selectedTask() == nil || m.selectedTask().ID != "auth-refactor" {
		t.Fatalf("expected auth-refactor selected, got %+v", m.selectedTask())
	}

	// Fresh is available without filling the footer with secondary commands.
	m.HandleEvent(clickCenter(findButtonHit(t, m.buttonHits, "more").box))
	menu := strings.Split(stripANSI(m.Render(110, 28)), "\n")
	for _, action := range []struct{ name, label string }{{"fresh", "Start with New Chats f"}, {"rename", "Rename Task… r"}, {"quit", "Close Explorer q"}} {
		h := findButtonHit(t, m.buttonHits, action.name)
		assertHitCovers(t, menu[h.box.y1-1], h.box, action.label)
	}
	res, done := m.HandleEvent(clickCenter(findButtonHit(t, m.buttonHits, "fresh").box))
	if !done || res.Action != ManagerResumeFresh || res.TaskID != "auth-refactor" {
		t.Fatalf("Fresh button should return ManagerResumeFresh, got %+v done=%v", res, done)
	}
	// Resume button resumes.
	m.Render(110, 28)
	res, done = m.HandleEvent(clickCenter(findButtonHit(t, m.buttonHits, "resume").box))
	if !done || res.Action != ManagerResume || res.TaskID != "auth-refactor" {
		t.Fatalf("Resume button should return ManagerResume, got %+v done=%v", res, done)
	}
	// Closing from Actions cancels.
	m.HandleEvent(keyRune('?'))
	m.Render(110, 28)
	res, done = m.HandleEvent(clickCenter(findButtonHit(t, m.buttonHits, "quit").box))
	if !done || res.Action != ManagerCancel {
		t.Fatalf("Quit button should return ManagerCancel, got %+v done=%v", res, done)
	}

	// Double-click on a task row resumes it through the manager.
	now := time.Date(2026, 12, 25, 18, 30, 0, 0, time.UTC)
	m2 := NewManagerModel(ManagerOptions{
		Tasks:        sampleTasks(),
		ProjectRoot:  "/Users/dev/app",
		InitialFocus: FocusTask,
		InitialScope: ScopeClosed,
	})
	m2.nowFn = func() time.Time { return now }
	m2.Render(110, 28)
	row0 := m2.rows(false)[0].box
	if _, done := m2.HandleEvent(clickCenter(row0)); done {
		t.Fatalf("first click should not exit")
	}
	now = now.Add(150 * time.Millisecond)
	res, done = m2.HandleEvent(clickCenter(row0))
	if !done || res.Action != ManagerResume || res.TaskID != "auth-refactor" {
		t.Fatalf("double-click task row should resume, got %+v done=%v", res, done)
	}
}

func TestManagerProjectsFooterMouseHitTesting(t *testing.T) {
	m := NewManagerModel(ManagerOptions{
		Tasks:        sampleTasks(),
		Projects:     sampleProjects(),
		ProjectRoot:  "/Users/dev/app",
		InitialFocus: FocusProject,
	})
	out := m.Render(110, 28)
	rows := strings.Split(out, "\n")
	plainFooter := stripANSI(rows[m.buttonHits[0].box.y1-1])
	if len(m.buttonHits) != 3 {
		t.Fatalf("expected Open, Tasks, New Task and Actions, got %q", plainFooter)
	}
	assertHitCovers(t, plainFooter, findButtonHit(t, m.buttonHits, "open").box, "↵ Open")
	assertHitCovers(t, plainFooter, findButtonHit(t, m.buttonHits, "new").box, "n New Task…")
	assertHitCovers(t, plainFooter, findButtonHit(t, m.buttonHits, "more").box, "? Actions")

	// Clicking Open acts on the selected project.
	m.HandleEvent(clickCenter(rowFor(t, m, "proj-empty").box))
	m.Render(110, 28)
	res, done := m.HandleEvent(clickCenter(findButtonHit(t, m.buttonHits, "open").box))
	want := ManagerResult{Action: ManagerOpenProject, ProjectKey: "proj-empty", ProjectRoot: "/Users/dev/empty"}
	if !done || res != want {
		t.Fatalf("Open button should open selected project, got %+v done=%v want %+v", res, done, want)
	}

	// Closing from Actions cancels.
	m.HandleEvent(keyRune('?'))
	m.Render(110, 28)
	res, done = m.HandleEvent(clickCenter(findButtonHit(t, m.buttonHits, "quit").box))
	if !done || res.Action != ManagerCancel {
		t.Fatalf("Quit button should return ManagerCancel, got %+v done=%v", res, done)
	}

	// Keyboard q and Esc also cancel.
	if res, done := m.HandleEvent(keyRune('q')); !done || res.Action != ManagerCancel {
		t.Fatalf("q should cancel, got %+v done=%v", res, done)
	}
	if res, done := m.HandleEvent(Event{Kind: EventKey, Key: KeyEsc}); !done || res.Action != ManagerCancel {
		t.Fatalf("Esc should cancel, got %+v done=%v", res, done)
	}
}

func TestManagerProjectPreviewAndTeamScope(t *testing.T) {
	tmp := t.TempDir()
	paths := config.NewPaths(filepath.Join(tmp, "cfg"), filepath.Join(tmp, "state"))
	if err := paths.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	projRoot := "/Users/dev/demo"
	projKey := config.ProjectKey(projRoot)
	projectTeamFile := paths.ProjectTeamFilePath(projKey)
	now := time.Date(2026, 12, 25, 16, 0, 0, 0, time.UTC)

	tasks := []*state.Task{
		{ID: "t-a", Name: "active-one", Project: projKey, Root: projRoot, Status: state.TaskStatusActive, UpdatedAt: now},
		{ID: "t-c", Name: "closed-one", Project: projKey, Root: projRoot, Status: state.TaskStatusClosed, UpdatedAt: now, ClosedAt: now},
		{ID: "t-other", Name: "other", Project: "other", Root: "/Users/dev/other", Status: state.TaskStatusClosed, UpdatedAt: now, ClosedAt: now},
	}
	projects := []config.ProjectRecord{
		{Key: projKey, Root: projRoot, Repos: []string{"backend", "frontend"}, SessionLabel: "demo"},
	}
	m := NewManagerModel(ManagerOptions{
		Tasks:    tasks,
		Projects: projects, InitialScope: ScopeAll,
		Paths:        paths,
		ProjectRoot:  projRoot,
		InitialFocus: FocusProject,
	})

	// No project team.md yet -> preview shows "No team file".
	plain := stripANSI(m.Render(120, 30))
	for _, want := range []string{"demo", "No team file", projRoot, "2 repos", "backend, frontend", "1 active · 1 closed", "active-one", "closed-one"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("expected project preview to contain %q, got:\n%s", want, plain)
		}
	}

	if strings.Contains(plain, projKey) || strings.Contains(plain, "t-other") || len(m.previewHits) != 2 {
		t.Fatalf("project preview exposed unrelated data or keys:\n%s", plain)
	}
	// Project-level team.md exists -> preview shows "Project team".
	if err := os.WriteFile(projectTeamFile, []byte("---\nlead: lead\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	plain = stripANSI(m.Render(120, 30))
	if !strings.Contains(plain, "Project team") {
		t.Fatalf("expected preview to show 'Project team' when project team.md exists, got:\n%s", plain)
	}
}

func TestManagerEmptyStateAndBounds(t *testing.T) {
	empty := NewManagerModel(ManagerOptions{InitialFocus: FocusProject, InitialScope: ScopeAll})
	plain := stripANSI(empty.Render(110, 28))
	if strings.Count(plain, "No tasks yet") != 1 || strings.Contains(plain, "↵ Open") || strings.Contains(plain, "Forget") {
		t.Fatal(plain)
	}
	for _, ev := range []Event{{Key: KeyEnter}, keyRune('o'), keyRune('f'), keyRune('d'), keyRune('?')} {
		if _, done := empty.HandleEvent(ev); done || empty.busy() {
			t.Fatalf("empty action %v", ev)
		}
	}

	// Render bounds for both initial selections across widths/heights, including CJK names.
	projects := append(sampleProjects(), config.ProjectRecord{
		Key: "proj-cjk", Root: "/Users/dev/项目-very-long-project-name", Repos: []string{"后端服务", "前端页面"}, SessionLabel: "cjk",
	})
	for _, tab := range []TreeFocus{FocusTask, FocusProject} {
		m := NewManagerModel(ManagerOptions{
			Tasks:        sampleTasks(),
			Projects:     projects,
			ProjectRoot:  "/Users/dev/app",
			InitialFocus: tab,
			InitialScope: ScopeAll,
		})
		for _, dims := range [][2]int{{40, 12}, {64, 20}, {76, 22}, {100, 26}, {128, 32}} {
			w, h := dims[0], dims[1]
			out := m.Render(w, h)
			lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
			if len(lines) > h {
				t.Fatalf("focus %v dims %dx%d: produced %d lines (> %d)", tab, w, h, len(lines), h)
			}
			for i, line := range lines {
				dw := displayWidth(stripANSI(line))
				if dw > w {
					t.Fatalf("focus %v dims %dx%d line %d exceeds width (%d > %d): %q", tab, w, h, i+1, dw, w, stripANSI(line))
				}
			}
		}
	}
}

func TestManagerProjectsSelectionAndScroll(t *testing.T) {
	var projects []config.ProjectRecord
	for _, name := range []string{"alpha", "beta", "gamma", "delta", "epsilon", "zeta", "eta", "theta", "iota", "kappa", "lambda", "mu"} {
		projects = append(projects, config.ProjectRecord{
			Key: "proj-" + name, Root: "/Users/dev/" + name, Repos: []string{"r1"},
		})
	}
	m := NewManagerModel(ManagerOptions{
		Projects:     projects,
		InitialFocus: FocusProject, InitialScope: ScopeAll,
	})
	m.Render(110, 12)
	if m.listRows < 1 {
		t.Fatalf("expected positive project list rows, got %d", m.listRows)
	}
	// Navigate to the last project with End; scroll must follow.
	m.HandleEvent(Event{Kind: EventKey, Key: KeyEnd})
	if m.selected != len(projects)-1 {
		t.Fatalf("End should jump to last project, got %d", m.selected)
	}
	if m.scroll == 0 {
		t.Fatalf("expected scroll to advance for long list")
	}
	// Clicking a visible row selects the right underlying project.
	m.Render(110, 12)
	hit := m.rows(true)[len(m.rows(true))-1]
	m.HandleEvent(clickCenter(hit.box))
	if m.selected != hit.index {
		t.Fatalf("clicking visible row should select index %d, got %d", hit.index, m.selected)
	}
	if m.selectedProjectRec().Key != hit.id.project.key {
		t.Fatalf("selected project key %q, want %q", m.selectedProjectRec().Key, hit.id.project.key)
	}
	// Home jumps back to the top.
	m.HandleEvent(Event{Kind: EventKey, Key: KeyHome})
	if m.selected != 0 || m.scroll != 0 {
		t.Fatalf("Home should reset selection/scroll, selected=%d scroll=%d", m.selected, m.scroll)
	}
}

func TestRenameOwnsTheWholeWindow(t *testing.T) {
	m := NewManagerModel(managerFixture())
	m.Render(110, 28)
	old := rowFor(t, m, "proj-app")
	m.HandleEvent(keyRune('r'))
	m.Render(110, 28)
	m.HandleEvent(clickCenter(old.box))
	if m.mode != modeRename || len(m.rowHits) > 0 || m.selectedTask() == nil {
		t.Fatal("project click escaped rename")
	}
	m.HandleEvent(Event{Key: KeyEsc})
	if m.mode != modeNormal {
		t.Fatal("rename was not cancelled")
	}
}

func TestManagerInitialStatusRendered(t *testing.T) {
	m := NewManagerModel(ManagerOptions{
		Tasks:         sampleTasks(),
		Projects:      sampleProjects(),
		ProjectRoot:   "/Users/dev/app",
		InitialFocus:  FocusTask,
		InitialScope:  ScopeAll,
		InitialStatus: "Resume failed: boom",
	})
	if plain := stripANSI(m.Render(110, 28)); !strings.Contains(plain, "Resume failed: boom") {
		t.Fatalf("Task selection should show initial status, got:\n%s", plain)
	}
	m.HandleEvent(keyRune('p'))
	if m.selectedProjectRec() == nil {
		t.Fatal("parent not selected")
	}
	if plain := stripANSI(m.Render(110, 28)); !strings.Contains(plain, "Resume failed: boom") {
		t.Fatalf("Project selection should keep initial status visible, got:\n%s", plain)
	}
}
