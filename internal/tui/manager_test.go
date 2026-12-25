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
)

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

func findTabHit(t *testing.T, hits []hitTab, tab ManagerTab) hitTab {
	t.Helper()
	for _, h := range hits {
		if h.tab == tab {
			return h
		}
	}
	t.Fatalf("no tab hit for tab %v in %+v", tab, hits)
	return hitTab{}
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
	if seg != want {
		t.Fatalf("hit box %+v covers %q, want %q (line %q)", box, seg, want, plain)
	}
}

// Compile-time check that the exported entry point has the required signature.
var _ func(ManagerOptions) (ManagerResult, error) = RunManager

func TestManagerClickTabSwitch(t *testing.T) {
	m := NewManagerModel(ManagerOptions{
		Tasks:        sampleTasks(),
		Projects:     sampleProjects(),
		ProjectRoot:  "/Users/dev/app",
		InitialTab:   TabTasks,
		InitialScope: ScopeClosed,
	})
	out := m.Render(110, 28)
	rows := strings.Split(out, "\n")
	plainHeader := stripANSI(rows[0])

	projHit := findTabHit(t, m.tabHits, TabProjects)
	taskHit := findTabHit(t, m.tabHits, TabTasks)
	assertHitCovers(t, plainHeader, projHit.box, "Projects")
	assertHitCovers(t, plainHeader, taskHit.box, "Tasks")

	// Click the Projects tab label.
	res, done := m.HandleEvent(clickCenter(projHit.box))
	if done || res != (ManagerResult{}) {
		t.Fatalf("clicking Projects tab should switch without exiting, got %+v done=%v", res, done)
	}
	if m.tab != TabProjects {
		t.Fatalf("expected TabProjects after click, got %v", m.tab)
	}

	// Re-render and verify Projects tab content is active.
	out = m.Render(110, 28)
	if plain := stripANSI(out); !strings.Contains(plain, "Projects (2)") || !strings.Contains(plain, "proj-app") {
		t.Fatalf("expected projects list after tab switch, got:\n%s", plain)
	}
	taskHit = findTabHit(t, m.tabHits, TabTasks)
	res, done = m.HandleEvent(clickCenter(taskHit.box))
	if done || m.tab != TabTasks {
		t.Fatalf("clicking Tasks tab should switch back, got tab=%v done=%v res=%+v", m.tab, done, res)
	}
}

func TestManagerKeyboardTabSwitch(t *testing.T) {
	m := NewManagerModel(ManagerOptions{
		Tasks:        sampleTasks(),
		Projects:     sampleProjects(),
		ProjectRoot:  "/Users/dev/app",
		InitialTab:   TabTasks,
		InitialScope: ScopeClosed,
	})
	m.Render(110, 28)

	// p switches to Projects.
	if _, done := m.HandleEvent(keyRune('p')); done || m.tab != TabProjects {
		t.Fatalf("p should switch to Projects, tab=%v done=%v", m.tab, done)
	}
	m.Render(110, 28)
	// t switches back to Tasks.
	if _, done := m.HandleEvent(keyRune('t')); done || m.tab != TabTasks {
		t.Fatalf("t should switch to Tasks, tab=%v done=%v", m.tab, done)
	}
	m.Render(110, 28)

	// In search mode, p is typed into the query instead of switching tabs.
	m.HandleEvent(keyRune('/'))
	m.HandleEvent(keyRune('p'))
	if m.tab != TabTasks {
		t.Fatalf("p in search mode must not switch tabs, tab=%v", m.tab)
	}
	if m.query != "p" {
		t.Fatalf("expected search query %q, got %q", "p", m.query)
	}
	m.HandleEvent(Event{Kind: EventKey, Key: KeyEsc}) // exit search mode

	// On Projects tab, p is a no-op and t switches back.
	m.switchTab(TabProjects)
	m.Render(110, 28)
	if _, done := m.HandleEvent(keyRune('p')); done || m.tab != TabProjects {
		t.Fatalf("p on Projects tab should stay, tab=%v done=%v", m.tab, done)
	}
	if _, done := m.HandleEvent(keyRune('t')); done || m.tab != TabTasks {
		t.Fatalf("t on Projects tab should switch to Tasks, tab=%v done=%v", m.tab, done)
	}
}

func TestManagerTaskActiveScopeAndScopes(t *testing.T) {
	m := NewManagerModel(ManagerOptions{
		Tasks:        sampleTasks(),
		Projects:     sampleProjects(),
		ProjectRoot:  "/Users/dev/app",
		InitialTab:   TabTasks,
		InitialScope: ScopeClosed,
	})
	out := m.Render(130, 28)
	if len(m.scopeHits) != 4 {
		t.Fatalf("expected 4 scope pills (Closed, This Dir, All, Active), got %d", len(m.scopeHits))
	}
	wantScopes := []Scope{ScopeClosed, ScopeHere, ScopeAll, ScopeActive}
	for i, want := range wantScopes {
		if m.scopeHits[i].scope != want {
			t.Fatalf("scope pill %d = %v, want %v", i, m.scopeHits[i].scope, want)
		}
	}
	plainHeader := stripANSI(strings.Split(out, "\n")[0])
	if !strings.Contains(plainHeader, "Active 1") {
		t.Fatalf("expected header to show Active 1, got %q", plainHeader)
	}
	assertHitCovers(t, plainHeader, m.scopeHits[3].box, "Active 1")

	// Key 4 selects the Active scope and shows only active tasks.
	m.HandleEvent(keyRune('4'))
	if m.scope != ScopeActive {
		t.Fatalf("key 4 should select ScopeActive, got %v", m.scope)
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

	// Clicking the Active pill selects it, and the empty state renders cleanly.
	m.HandleEvent(clickCenter(m.scopeHits[3].box))
	if m.scope != ScopeActive || len(m.visibleTasks()) != 1 {
		t.Fatalf("clicking Active pill should select ScopeActive with 1 task, scope=%v count=%d", m.scope, len(m.visibleTasks()))
	}

	// Clicking All pill reveals everything again.
	m.HandleEvent(clickCenter(m.scopeHits[2].box))
	if m.scope != ScopeAll || len(m.visibleTasks()) != 4 {
		t.Fatalf("clicking All pill should select ScopeAll, scope=%v count=%d", m.scope, len(m.visibleTasks()))
	}
}

func TestManagerProjectRowClickAndDoubleClickOpen(t *testing.T) {
	now := time.Date(2026, 12, 25, 18, 0, 0, 0, time.UTC)
	m := NewManagerModel(ManagerOptions{
		Tasks:       sampleTasks(),
		Projects:    sampleProjects(),
		ProjectRoot: "/Users/dev/app",
		InitialTab:  TabProjects,
	})
	m.nowFn = func() time.Time { return now }
	m.Render(110, 28)
	if len(m.projectRowHits) != 2 {
		t.Fatalf("expected 2 project rows, got %d", len(m.projectRowHits))
	}
	row0 := m.projectRowHits[0]
	row1 := m.projectRowHits[1]
	if row0.key != "proj-app" || row1.key != "proj-empty" {
		t.Fatalf("unexpected project row order: %+v %+v", row0, row1)
	}

	// Single click row 1 selects it without exiting.
	res, done := m.HandleEvent(clickCenter(row1.box))
	if done || m.selectedProject != 1 {
		t.Fatalf("single click row 1 should select without exit, selected=%d done=%v res=%+v", m.selectedProject, done, res)
	}

	// Single click row 0 selects it...
	now = now.Add(time.Second)
	res, done = m.HandleEvent(clickCenter(row0.box))
	if done || m.selectedProject != 0 {
		t.Fatalf("single click row 0 should select, selected=%d done=%v res=%+v", m.selectedProject, done, res)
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

	// Mouse wheel moves project selection.
	m.HandleEvent(Event{Kind: EventMouse, Mouse: MouseWheelDown})
	if m.selectedProject != 1 {
		t.Fatalf("wheel down should select row 1, got %d", m.selectedProject)
	}
	m.HandleEvent(Event{Kind: EventMouse, Mouse: MouseWheelUp})
	if m.selectedProject != 0 {
		t.Fatalf("wheel up should select row 0, got %d", m.selectedProject)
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
		Tasks:       sampleTasks(),
		Projects:    sampleProjects(),
		ProjectRoot: "/Users/dev/app",
		InitialTab:  TabProjects,
		OnForget: func(key string) error {
			forgotten = append(forgotten, key)
			return nil
		},
	})
	m.Render(110, 28)

	// Select the second project and press f, then cancel with n.
	m.HandleEvent(Event{Kind: EventKey, Key: KeyDown})
	m.HandleEvent(keyRune('f'))
	if m.projMode != projModeConfirmForget {
		t.Fatalf("f should enter forget confirmation, mode=%v", m.projMode)
	}
	plain := stripANSI(m.Render(110, 28))
	if !strings.Contains(plain, `Forget project "empty"`) {
		t.Fatalf("expected forget confirmation prompt, got:\n%s", plain)
	}
	m.HandleEvent(keyRune('n'))
	if m.projMode != projModeNormal || len(forgotten) != 0 || len(m.projects) != 2 {
		t.Fatalf("n should cancel forget, mode=%v forgotten=%v projects=%d", m.projMode, forgotten, len(m.projects))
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
	if m.tab != TabProjects {
		t.Fatalf("forget should stay on Projects tab, got %v", m.tab)
	}
	plain = stripANSI(m.Render(110, 28))
	if strings.Contains(plain, "Forget project") || !strings.Contains(plain, "Forgot empty") {
		t.Fatalf("expected success status after forget, got:\n%s", plain)
	}

	// Forget via the clickable footer button, cancelled with Esc.
	hit := findButtonHit(t, m.projectButtonHits, "forget")
	m.HandleEvent(clickCenter(hit.box))
	if m.projMode != projModeConfirmForget {
		t.Fatalf("clicking Forget should enter confirmation, mode=%v", m.projMode)
	}
	m.HandleEvent(Event{Kind: EventKey, Key: KeyEsc})
	if m.projMode != projModeNormal || len(m.projects) != 1 {
		t.Fatalf("Esc should cancel forget, mode=%v projects=%d", m.projMode, len(m.projects))
	}

	// Forget callback error keeps the row.
	errM := NewManagerModel(ManagerOptions{
		Projects:   sampleProjects(),
		InitialTab: TabProjects,
		OnForget:   func(key string) error { return errors.New("boom") },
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
		InitialTab:   TabTasks,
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
	if len(m.rowHits) != 2 {
		t.Fatalf("expected 2 closed task rows, got %d", len(m.rowHits))
	}
	// Select the second closed task (auth-refactor, under /Users/dev/app).
	m.HandleEvent(Event{Kind: EventKey, Key: KeyDown})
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
		if h.taskID == "auth-refactor" {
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

	// Rename/delete via footer mouse buttons as well.
	m.Render(110, 28)
	renameHit := findButtonHit(t, m.buttonHits, "rename")
	m.HandleEvent(clickCenter(renameHit.box))
	if m.mode != modeRename {
		t.Fatalf("clicking Rename should enter rename mode, mode=%v", m.mode)
	}
	m.HandleEvent(Event{Kind: EventKey, Key: KeyEsc})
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
		ProjectRoot:  "/Users/dev/app",
		InitialTab:   TabTasks,
		InitialScope: ScopeClosed,
	})
	out := m.Render(110, 28)
	rows := strings.Split(out, "\n")
	plainFooter := stripANSI(rows[len(rows)-2]) // footer is the final line (trailing "\n" adds empty element)
	if len(m.buttonHits) != 6 {
		t.Fatalf("expected 6 task footer buttons, got %d", len(m.buttonHits))
	}
	assertHitCovers(t, plainFooter, findButtonHit(t, m.buttonHits, "resume").box, "↵ Resume")
	assertHitCovers(t, plainFooter, findButtonHit(t, m.buttonHits, "fresh").box, "f Fresh")
	assertHitCovers(t, plainFooter, findButtonHit(t, m.buttonHits, "rename").box, "r Rename")
	assertHitCovers(t, plainFooter, findButtonHit(t, m.buttonHits, "archive").box, "a Archive")
	assertHitCovers(t, plainFooter, findButtonHit(t, m.buttonHits, "delete").box, "d Delete")
	assertHitCovers(t, plainFooter, findButtonHit(t, m.buttonHits, "quit").box, "q Quit")

	// Select auth-refactor (second closed row).
	m.HandleEvent(Event{Kind: EventKey, Key: KeyDown})
	if m.selectedTask() == nil || m.selectedTask().ID != "auth-refactor" {
		t.Fatalf("expected auth-refactor selected, got %+v", m.selectedTask())
	}

	// Fresh button resumes fresh.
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
	// Quit button cancels.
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
		InitialTab:   TabTasks,
		InitialScope: ScopeClosed,
	})
	m2.nowFn = func() time.Time { return now }
	m2.Render(110, 28)
	row0 := m2.rowHits[0].box
	if _, done := m2.HandleEvent(clickCenter(row0)); done {
		t.Fatalf("first click should not exit")
	}
	now = now.Add(150 * time.Millisecond)
	res, done = m2.HandleEvent(clickCenter(row0))
	if !done || res.Action != ManagerResume || res.TaskID != "window-01a27852-9948-7854-9f5b-7c1ffc8a5c11" {
		t.Fatalf("double-click task row should resume, got %+v done=%v", res, done)
	}
}

func TestManagerProjectsFooterMouseHitTesting(t *testing.T) {
	m := NewManagerModel(ManagerOptions{
		Tasks:       sampleTasks(),
		Projects:    sampleProjects(),
		ProjectRoot: "/Users/dev/app",
		InitialTab:  TabProjects,
	})
	out := m.Render(110, 28)
	rows := strings.Split(out, "\n")
	plainFooter := stripANSI(rows[len(rows)-2])
	if len(m.projectButtonHits) != 3 {
		t.Fatalf("expected 3 project footer buttons, got %d", len(m.projectButtonHits))
	}
	assertHitCovers(t, plainFooter, findButtonHit(t, m.projectButtonHits, "open").box, "↵ Open")
	assertHitCovers(t, plainFooter, findButtonHit(t, m.projectButtonHits, "forget").box, "f Forget")
	assertHitCovers(t, plainFooter, findButtonHit(t, m.projectButtonHits, "quit").box, "q Quit")

	// Selecting row 1 then clicking Open opens that project.
	m.HandleEvent(clickCenter(m.projectRowHits[1].box))
	m.Render(110, 28)
	res, done := m.HandleEvent(clickCenter(findButtonHit(t, m.projectButtonHits, "open").box))
	want := ManagerResult{Action: ManagerOpenProject, ProjectKey: "proj-empty", ProjectRoot: "/Users/dev/empty"}
	if !done || res != want {
		t.Fatalf("Open button should open selected project, got %+v done=%v want %+v", res, done, want)
	}

	// Quit button cancels.
	m.Render(110, 28)
	res, done = m.HandleEvent(clickCenter(findButtonHit(t, m.projectButtonHits, "quit").box))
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
		Tasks:       tasks,
		Projects:    projects,
		Paths:       paths,
		ProjectRoot: projRoot,
		InitialTab:  TabProjects,
	})

	// No project team.md yet -> preview shows "team blank".
	plain := stripANSI(m.Render(120, 30))
	for _, want := range []string{"demo", "team blank", projKey, projRoot, "2 · backend, frontend", "1 active · 1 closed", "2 repos · 1 active / 1 closed"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("expected projects tab to contain %q, got:\n%s", want, plain)
		}
	}

	// Project-level team.md exists -> preview and row scope show "team project".
	if err := os.WriteFile(projectTeamFile, []byte("---\nlead: lead\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	plain = stripANSI(m.Render(120, 30))
	if !strings.Contains(plain, "team project") {
		t.Fatalf("expected preview to show 'team project' when project team.md exists, got:\n%s", plain)
	}
}

func TestManagerProjectsEmptyStateAndBounds(t *testing.T) {
	empty := NewManagerModel(ManagerOptions{
		Tasks:       sampleTasks(),
		InitialTab:  TabProjects,
		ProjectRoot: "/Users/dev/app",
	})
	plain := stripANSI(empty.Render(110, 28))
	if !strings.Contains(plain, "No registered projects") || !strings.Contains(plain, "No projects yet") {
		t.Fatalf("expected empty projects state, got:\n%s", plain)
	}
	// Actions on an empty list are no-ops.
	if res, done := empty.HandleEvent(Event{Kind: EventKey, Key: KeyEnter}); done {
		t.Fatalf("Enter on empty projects should not exit, got %+v", res)
	}
	if res, done := empty.HandleEvent(keyRune('o')); done {
		t.Fatalf("o on empty projects should not exit, got %+v", res)
	}
	if res, done := empty.HandleEvent(keyRune('f')); done || empty.projMode != projModeNormal {
		t.Fatalf("f on empty projects should be a no-op, got %+v done=%v mode=%v", res, done, empty.projMode)
	}

	// Render bounds for both tabs across widths/heights, including CJK names.
	projects := append(sampleProjects(), config.ProjectRecord{
		Key: "proj-cjk", Root: "/Users/dev/项目-very-long-project-name", Repos: []string{"后端服务", "前端页面"}, SessionLabel: "cjk",
	})
	for _, tab := range []ManagerTab{TabTasks, TabProjects} {
		m := NewManagerModel(ManagerOptions{
			Tasks:        sampleTasks(),
			Projects:     projects,
			ProjectRoot:  "/Users/dev/app",
			InitialTab:   tab,
			InitialScope: ScopeAll,
		})
		for _, dims := range [][2]int{{40, 12}, {64, 20}, {76, 22}, {100, 26}, {128, 32}} {
			w, h := dims[0], dims[1]
			out := m.Render(w, h)
			lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
			if len(lines) > h {
				t.Fatalf("tab %v dims %dx%d: produced %d lines (> %d)", tab, w, h, len(lines), h)
			}
			for i, line := range lines {
				dw := displayWidth(stripANSI(line))
				if dw > w {
					t.Fatalf("tab %v dims %dx%d line %d exceeds width (%d > %d): %q", tab, w, h, i+1, dw, w, stripANSI(line))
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
		Projects:   projects,
		InitialTab: TabProjects,
	})
	m.Render(110, 12)
	if m.projectListRows < 1 {
		t.Fatalf("expected positive project list rows, got %d", m.projectListRows)
	}
	// Navigate to the last project with End; scroll must follow.
	m.HandleEvent(Event{Kind: EventKey, Key: KeyEnd})
	if m.selectedProject != len(projects)-1 {
		t.Fatalf("End should jump to last project, got %d", m.selectedProject)
	}
	if m.projectScroll == 0 {
		t.Fatalf("expected scroll to advance for long list")
	}
	// Clicking a visible row selects the right underlying project.
	m.Render(110, 12)
	hit := m.projectRowHits[len(m.projectRowHits)-1]
	m.HandleEvent(clickCenter(hit.box))
	if m.selectedProject != hit.index {
		t.Fatalf("clicking visible row should select index %d, got %d", hit.index, m.selectedProject)
	}
	if m.selectedProjectRec().Key != hit.key {
		t.Fatalf("selected project key %q, want %q", m.selectedProjectRec().Key, hit.key)
	}
	// Home jumps back to the top.
	m.HandleEvent(Event{Kind: EventKey, Key: KeyHome})
	if m.selectedProject != 0 || m.projectScroll != 0 {
		t.Fatalf("Home should reset selection/scroll, selected=%d scroll=%d", m.selectedProject, m.projectScroll)
	}
}

func TestManagerTabSwitchClearsTaskInputMode(t *testing.T) {
	m := NewManagerModel(ManagerOptions{
		Tasks:        sampleTasks(),
		Projects:     sampleProjects(),
		ProjectRoot:  "/Users/dev/app",
		InitialTab:   TabTasks,
		InitialScope: ScopeClosed,
	})
	m.Render(110, 28)
	m.HandleEvent(keyRune('r')) // rename mode
	if m.mode != modeRename {
		t.Fatalf("expected rename mode, got %v", m.mode)
	}
	// Clicking the Projects tab still switches and cancels rename mode.
	projHit := findTabHit(t, m.tabHits, TabProjects)
	if _, done := m.HandleEvent(clickCenter(projHit.box)); done {
		t.Fatalf("tab click should not exit")
	}
	if m.tab != TabProjects || m.mode != modeNormal {
		t.Fatalf("expected Projects tab with normal mode, tab=%v mode=%v", m.tab, m.mode)
	}
}

func TestManagerInitialStatusRendered(t *testing.T) {
	m := NewManagerModel(ManagerOptions{
		Tasks:         sampleTasks(),
		Projects:      sampleProjects(),
		ProjectRoot:   "/Users/dev/app",
		InitialTab:    TabTasks,
		InitialScope:  ScopeAll,
		InitialStatus: "Resume failed: boom",
	})
	if plain := stripANSI(m.Render(110, 28)); !strings.Contains(plain, "Resume failed: boom") {
		t.Fatalf("Tasks tab should show initial status, got:\n%s", plain)
	}
	projHit := findTabHit(t, m.tabHits, TabProjects)
	m.HandleEvent(clickCenter(projHit.box))
	if m.tab != TabProjects {
		t.Fatalf("expected TabProjects after click, got %v", m.tab)
	}
	if plain := stripANSI(m.Render(110, 28)); !strings.Contains(plain, "Resume failed: boom") {
		t.Fatalf("Projects tab should keep initial status visible, got:\n%s", plain)
	}
}
