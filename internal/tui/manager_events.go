package tui

import (
	"strings"
	"time"
	"unicode"

	"github.com/smarticen/rex-ade/internal/display"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/terminal"
)

// Each command has one availability rule. Keyboard shortcuts, footer buttons
// and double-clicks all dispatch through the same set.
type command struct{ name, key, label string }

func (m *ManagerModel) actions() []command {
	cancel := command{"cancel", "Esc", "Cancel"}
	quit := command{"quit", "q", "Quit"}
	switch {
	case m.mode == modeConfirmForget:
		return []command{{"confirm", "y", "Forget"}, cancel}
	case m.mode == modeConfirmDelete:
		return []command{{"confirm", "y", "Delete"}, cancel}
	case m.editingName():
		if strings.TrimSpace(m.editor.value()) == "" {
			return []command{cancel}
		}
		if m.mode == modeNewTask {
			return []command{{"create", "↵", "Create"}, cancel}
		}
		return []command{{"save", "↵", "Save"}, cancel}
	case m.mode == modeSearch:
		if m.query != "" {
			cancel.label = "Clear"
		}
		return []command{{"apply", "↵", "Apply"}, cancel}
	case m.selectedProjectRec() != nil:
		g := m.current().group
		var items []command
		registered := g.Registered && strings.TrimSpace(g.Project.Key) != ""
		if registered && strings.TrimSpace(g.Project.Root) != "" {
			items = append(items, command{"open", "↵", "Open"}, command{"new", "n", display.NewTask})
		}
		if len(g.matched) > 0 {
			key, label := "Space", "Collapse"
			if len(items) == 0 {
				key = "↵"
			}
			if m.folds()[g.id] {
				label = "Expand"
			}
			items = append(items, command{"toggle", key, label})
		}
		if registered {
			items = append(items, command{"forget", "f", "Forget"})
		}
		return append(items, quit)
	}
	t := m.selectedTask()
	if t == nil || strings.TrimSpace(t.ID) == "" {
		return []command{quit}
	}
	rename := command{"rename", "r", "Rename"}
	if t.Status == state.TaskStatusActive {
		return []command{{"resume", "↵", "Focus"}, rename, quit}
	}
	var buttons []command
	if panes := m.taskPanes(t); len(panes) > 0 && panes[0].Lead {
		if m.restore.Fresh {
			buttons = append(buttons, command{"fresh", "↵", "Fresh"})
		} else {
			buttons = append(buttons, command{"resume", "↵", "Resume"}, command{"fresh", "f", "Fresh"})
		}
	}
	buttons = append(buttons, rename)
	if t.Status != state.TaskStatusArchived {
		buttons = append(buttons, command{"archive", "a", "Archive"})
	}
	return append(buttons, command{"delete", "d", "Delete"}, quit)
}

func (m *ManagerModel) editingName() bool {
	return m.mode == modeRename || m.mode == modeNewTask
}

func (m *ManagerModel) busy() bool {
	return m.mode == modeScope || m.mode == modeActions || m.editingName() || m.mode == modeConfirmDelete || m.mode == modeConfirmForget
}

func (m *ManagerModel) endInput() {
	m.mode = modeNormal
	m.editor, m.targetID = textEditor{}, ""
	m.trigger = rect{}
}

func (m *ManagerModel) search() {
	m.details = false
	m.mode = modeSearch
	m.editor = textEditor{left: m.query}
}

// HandleEvent updates the model. Pasted text never passes through the shortcut
// dispatcher, including while a confirmation is visible.
func (m *ManagerModel) HandleEvent(ev Event) (ManagerResult, bool) {
	if ev.Kind != EventResize {
		m.pendingReveal = ""
	}
	if ev.Kind == EventMouse {
		return m.handleMouse(ev)
	}
	m.lastClickID = treeKey{}
	if ev.Kind == EventKey && ev.Key == KeyCtrlC {
		return ManagerResult{}, true
	}
	if ev.Kind == EventPaste {
		if m.mode == modeSearch || m.editingName() {
			m.edit(ev)
		}
		return ManagerResult{}, false
	}
	if ev.Kind != EventKey {
		return ManagerResult{}, false
	}
	if m.mode == modeScope {
		m.handleScopeKey(ev)
		return ManagerResult{}, false
	}
	if m.mode == modeActions {
		return m.handleMenuKey(ev)
	}
	if m.mode == modeSearch || m.editingName() {
		switch ev.Key {
		case KeyEsc:
			return m.dispatch("Esc")
		case KeyEnter:
			return m.dispatch("↵")
		case KeyCtrlR:
			m.requestRefresh()
		case KeyUp, KeyDown, KeyPgUp, KeyPgDn, KeyTab, KeyShiftTab:
			if m.mode == modeSearch {
				m.move(ev.Key)
			}
		default:
			m.edit(ev)
		}
		return ManagerResult{}, false
	}
	if m.busy() {
		if ev.Key == KeyEsc || ev.Key == KeyRune && strings.ContainsRune("nNqQ", ev.Rune) {
			return m.dispatch("Esc")
		}
		if ev.Key == KeyRune && unicode.ToLower(ev.Rune) == 'y' {
			return m.dispatch("y")
		}
		return ManagerResult{}, false
	}
	switch ev.Key {
	case KeyEsc, KeyCtrlD:
		if m.details {
			m.details = false
		} else if m.query != "" {
			m.setQuery("")
		} else {
			return m.dispatch("q")
		}
	case KeyCtrlR:
		m.requestRefresh()
	case KeyEnter:
		return m.dispatch("↵")
	case KeyRight:
		m.drillDown()
	case KeyLeft:
		m.back()
	case KeyRune:
		switch ev.Rune {
		case 'j':
			m.move(KeyDown)
		case 'k':
			m.move(KeyUp)
		case 'g':
			m.move(KeyHome)
		case 'G':
			m.move(KeyEnd)
		case '/':
			m.search()
		case '?':
			m.openMenu()
		case 's', 'S':
			m.openScopes()
		case 't', 'T':
			m.child()
		case 'p', 'P':
			m.nextProject()
		case '1', '2', '3', '4':
			m.setScope(Scope(ev.Rune - '1'))
		case 'z', 'Z':
			if !m.details {
				m.toggleAll()
			}
		case ' ':
			if row := m.current(); row != nil && !m.details {
				m.toggle(row.group)
			}
		case 'f', 'F':
			if m.selectedProjectRec() != nil {
				return m.dispatch("forget")
			}
			return m.dispatch("fresh")
		case 'o', 'O':
			return m.dispatch("open")
		case 'x', 'X':
			return m.dispatch("forget")
		default:
			return m.dispatch(string(unicode.ToLower(ev.Rune)))
		}
	default:
		m.move(ev.Key)
	}
	return ManagerResult{}, false
}

func (m *ManagerModel) requestRefresh() {
	if m.opts.OnRefresh != nil && !m.refreshing && !m.busy() {
		m.refreshRequested = true
	}
}

func (m *ManagerModel) drillDown() {
	if m.selectedProjectRec() != nil {
		m.child()
	} else if m.selectedTask() != nil && !m.details {
		m.details, m.detailScroll, m.focusPane, m.focusAlias = true, 0, 0, ""
	}
}

func (m *ManagerModel) back() {
	switch {
	case m.details:
		m.details = false
	case m.selectedTask() != nil:
		m.parent()
	case m.current() != nil && !m.folds()[m.current().group.id]:
		m.toggle(m.current().group)
	}
}

func (m *ManagerModel) move(key KeyKind) {
	if key == KeyTab || key == KeyShiftTab {
		delta := Scope(1)
		if key == KeyShiftTab {
			delta = -1
		}
		m.setScope((m.scope + scopeCount + delta) % scopeCount)
		return
	}
	index, rows, total := &m.selected, m.listRows, len(m.nodes)
	if m.details {
		index, rows, total = &m.detailScroll, m.detailRows, m.detailLimit+1
	}
	if rows < 1 {
		rows = 1
	}
	switch key {
	case KeyHome:
		*index = 0
	case KeyEnd:
		*index = total - 1
	case KeyUp:
		*index--
	case KeyDown:
		*index++
	case KeyPgUp:
		*index -= rows
	case KeyPgDn:
		*index += rows
	}
	if m.details {
		m.clampDetail()
		return
	}
	m.clamp()
}

func (m *ManagerModel) clampDetail() {
	if m.detailScroll > m.detailLimit {
		m.detailScroll = m.detailLimit
	}
	if m.detailScroll < 0 {
		m.detailScroll = 0
	}
}

func (m *ManagerModel) dispatch(key string) (ManagerResult, bool) {
	for _, action := range m.actions() {
		if action.name != key && action.key != key {
			continue
		}
		switch action.name {
		case "quit":
			return ManagerResult{}, true
		case "toggle":
			m.toggle(m.current().group)
		case "open":
			rec := m.selectedProjectRec()
			return ManagerResult{Action: ManagerOpenProject, ProjectKey: rec.Key, ProjectRoot: rec.Root}, true
		case "new":
			m.mode, m.targetID = modeNewTask, m.selectedProjectRec().Key
			m.editor = textEditor{}
		case "create":
			rec := m.selectedProjectRec()
			if rec == nil || rec.Key != m.targetID || !m.current().group.Registered {
				m.endInput()
				m.setStatus("Project no longer available", true)
				break
			}
			return ManagerResult{Action: ManagerCreateTask, ProjectKey: rec.Key, ProjectRoot: rec.Root, TaskName: strings.TrimSpace(m.editor.value())}, true
		case "resume", "fresh":
			task := m.selectedTask()
			result := ManagerResult{Action: ManagerResume, TaskID: task.ID, TaskStatus: task.Status}
			if action.name == "fresh" {
				result.Action = ManagerResumeFresh
			}
			return result, true
		case "forget":
			m.mode, m.targetID = modeConfirmForget, m.selectedProjectRec().Key
		case "delete":
			m.mode, m.targetID = modeConfirmDelete, m.selectedTask().ID
		case "rename":
			t := m.selectedTask()
			m.mode, m.targetID = modeRename, t.ID
			if !display.AutomaticName(t) {
				m.editor = textEditor{left: display.TaskName(t)}
			}
		case "archive", "save", "confirm":
			m.change(action.name)
			m.endInput()
		case "cancel", "apply":
			if m.mode == modeSearch && action.name == "cancel" {
				m.setQuery("")
			}
			m.endInput()
		}
		break
	}
	return ManagerResult{}, false
}

// Split at a grapheme boundary so moving, backspacing or deleting never tears
// an emoji, combining accent or other multi-rune character in half.
type textEditor struct{ left, right string }

func (e textEditor) value() string { return e.left + e.right }

func (m *ManagerModel) edit(ev Event) {
	e := &m.editor
	if ev.Kind == EventPaste {
		e.left += terminal.Clean(ev.Text)
	} else {
		switch ev.Key {
		case KeyRune:
			e.left += terminal.Clean(string(ev.Rune))
		case KeyCtrlU:
			e.left, e.right = "", ""
		case KeyBackspace:
			e.left = terminal.Backspace(e.left)
		case KeyDelete:
			e.right = terminal.DeleteFirst(e.right)
		case KeyLeft:
			before := terminal.Backspace(e.left)
			e.right, e.left = e.left[len(before):]+e.right, before
		case KeyRight:
			after := terminal.DeleteFirst(e.right)
			e.left, e.right = e.left+e.right[:len(e.right)-len(after)], after
		case KeyHome:
			e.left, e.right = "", e.value()
		case KeyEnd:
			e.left, e.right = e.value(), ""
		}
	}
	if m.mode == modeSearch && m.query != e.value() {
		m.setQuery(e.value())
	}
}

func (m *ManagerModel) handleMouse(ev Event) (ManagerResult, bool) {
	if ev.Mouse != MouseLeftPress && ev.Mouse != MouseWheelUp && ev.Mouse != MouseWheelDown {
		return ManagerResult{}, false
	}
	last := m.lastClickID
	m.lastClickID = treeKey{}
	if ev.Mouse != MouseLeftPress {
		if m.mode == modeActions || m.mode == modeScope {
			if ev.Mouse == MouseWheelDown {
				m.menuMove(1)
			} else {
				m.menuMove(-1)
			}
		} else if !m.busy() {
			if ev.Mouse == MouseWheelUp {
				m.move(KeyUp)
			} else {
				m.move(KeyDown)
			}
		}
		return ManagerResult{}, false
	}

	x, y := ev.MouseX, ev.MouseY
	if m.mode == modeScope {
		for _, hit := range m.scopeHits {
			if hit.box.contains(x, y) {
				m.chooseScope(hit.scope)
				return ManagerResult{}, false
			}
		}
		for _, hit := range m.buttonHits {
			if hit.action == "cancel" && hit.box.contains(x, y) {
				m.endInput()
			}
		}
		return ManagerResult{}, false
	}
	for _, hit := range m.buttonHits {
		if hit.box.contains(x, y) {
			if m.mode == modeActions {
				return m.chooseMenu(hit.action, hit.box)
			}
			if hit.action == "more" && !m.busy() {
				m.openMenu()
				return ManagerResult{}, false
			}
			if hit.action == "delete" || hit.action == "forget" {
				m.trigger = hit.box
			}
			return m.dispatch(hit.action)
		}
	}
	if m.busy() {
		return ManagerResult{}, false
	}
	for _, hit := range m.auxHits {
		if !hit.box.contains(x, y) {
			continue
		}
		switch hit.action {
		case "search":
			m.search()
		case "clear":
			m.setQuery("")
			m.endInput()
		case "scope":
			m.openScopes()
		case "tasks", "details":
			m.drillDown()
		case "back":
			m.back()
		case "refresh":
			m.requestRefresh()
		}
		return ManagerResult{}, false
	}
	for _, hit := range m.previewHits {
		if !hit.box.contains(x, y) {
			continue
		}
		m.endInput()
		row := m.current()
		if row != nil && hit.pane > 0 && row.task != nil && row.task.ID == hit.taskID {
			m.drillDown()
			m.focusPane = hit.pane
		} else if hit.pane == 0 && row != nil && row.task == nil {
			m.revealTask(row.group, hit.taskID)
		}
		return ManagerResult{}, false
	}
	for _, hit := range m.rowHits {
		if !hit.box.contains(x, y) || hit.index >= len(m.nodes) || m.nodes[hit.index].key() != hit.id {
			continue
		}
		m.endInput()
		m.selected = hit.index
		if x <= hit.foldEnd && hit.id.heading {
			m.toggle(m.current().group)
			return ManagerResult{}, false
		}
		return m.clickRow(hit.id, last)
	}
	return ManagerResult{}, false
}

func (m *ManagerModel) clickRow(id, last treeKey) (ManagerResult, bool) {
	now := m.nowFn()
	if elapsed := now.Sub(m.lastClickTime); last == id && id != (treeKey{}) && elapsed >= 0 && elapsed <= 450*time.Millisecond {
		return m.dispatch("↵")
	}
	m.lastClickID, m.lastClickTime = id, now
	return ManagerResult{}, false
}
