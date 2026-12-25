package tui

import (
	"bytes"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/team"
)

// Scope controls which tasks are visible in the picker.
type Scope int

const (
	ScopeClosed Scope = iota
	ScopeHere
	ScopeAll
	// ScopeActive shows only currently active tasks. It is appended after the
	// original three scopes and is used by the unified manager TUI.
	ScopeActive
)

// PickerAction is the outcome returned by RunTaskPicker.
type PickerAction int

const (
	ActionCancel PickerAction = iota
	ActionResume
	ActionResumeFresh
)

// PickerOptions configures the interactive task picker.
type PickerOptions struct {
	Tasks        []*state.Task
	Paths        config.Paths
	ProjectRoot  string
	InitialScope Scope
	OnRename     func(taskID, newName string) (*state.Task, error)
	OnArchive    func(taskID string) (*state.Task, error)
	OnDelete     func(taskID string) error
	In           *os.File
	Out          *os.File
}

// PickerResult describes the user's final selection.
type PickerResult struct {
	Action PickerAction
	TaskID string
}

type inputMode int

const (
	modeNormal inputMode = iota
	modeSearch
	modeRename
	modeConfirmDelete
)

type rect struct {
	x1, y1 int // 1-based inclusive
	x2, y2 int // 1-based inclusive
}

func (r rect) contains(x, y int) bool {
	return x >= r.x1 && x <= r.x2 && y >= r.y1 && y <= r.y2
}

type hitScope struct {
	box   rect
	scope Scope
}

type hitRow struct {
	box    rect
	taskID string
	index  int
}

type hitButton struct {
	box    rect
	action string
}

// PickerModel holds the pure state of the interactive task picker.
type PickerModel struct {
	tasks       []*state.Task
	paths       config.Paths
	projectRoot string
	scope       Scope
	query       string
	mode        inputMode
	renameBuf   []rune
	searchBuf   []rune
	selected    int
	scroll      int
	statusMsg   string
	statusErr   bool
	statusUntil time.Time

	onRename  func(taskID, newName string) (*state.Task, error)
	onArchive func(taskID string) (*state.Task, error)
	onDelete  func(taskID string) error

	// Click tracking for double-click detection.
	lastClickID   string
	lastClickTime time.Time
	nowFn         func() time.Time

	// Hit-test regions populated by Render().
	scopeHits  []hitScope
	searchHit  rect
	rowHits    []hitRow
	buttonHits []hitButton
	listBox    rect
	listRows   int
}

// NewPickerModel creates a PickerModel ready for rendering and event handling.
func NewPickerModel(opts PickerOptions) *PickerModel {
	tasks := make([]*state.Task, 0, len(opts.Tasks))
	for _, t := range opts.Tasks {
		if t != nil {
			tasks = append(tasks, cloneTask(t))
		}
	}
	m := &PickerModel{
		tasks:       tasks,
		paths:       opts.Paths,
		projectRoot: opts.ProjectRoot,
		scope:       opts.InitialScope,
		onRename:    opts.OnRename,
		onArchive:   opts.OnArchive,
		onDelete:    opts.OnDelete,
		nowFn:       time.Now,
	}
	// If the requested initial scope is empty but tasks exist overall, switch to All.
	if len(m.visibleTasks()) == 0 && len(m.tasks) > 0 {
		m.scope = ScopeAll
	}
	return m
}

func cloneTask(t *state.Task) *state.Task {
	cp := *t
	if len(t.Panes) > 0 {
		cp.Panes = make([]state.TaskPane, len(t.Panes))
		copy(cp.Panes, t.Panes)
	}
	return &cp
}

// RunTaskPicker runs the full-screen interactive picker on a terminal.
func RunTaskPicker(opts PickerOptions) (PickerResult, error) {
	inFile := opts.In
	if inFile == nil {
		inFile = os.Stdin
	}
	outFile := opts.Out
	if outFile == nil {
		outFile = os.Stdout
	}
	restore, err := EnableRawMode(inFile.Fd())
	if err != nil {
		return PickerResult{}, err
	}
	defer restore()

	// Alternate screen, hide cursor, enable SGR mouse tracking (press + wheel).
	_, _ = outFile.WriteString("\x1b[?1049h\x1b[?25l\x1b[?1000h\x1b[?1006h")
	cleanupTerm := func() {
		_, _ = outFile.WriteString("\x1b[?1006l\x1b[?1000l\x1b[?25h\x1b[?1049l")
		restore()
	}
	defer cleanupTerm()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	events, stopInput := StartInputReader(inFile)
	defer stopInput()

	resizeCh, stopResize := WatchResize()
	defer stopResize()

	model := NewPickerModel(opts)
	draw := func() {
		w, h, ok := TerminalSize(outFile.Fd())
		if !ok || w <= 0 || h <= 0 {
			w, h = 100, 28
		}
		frame := model.Render(w, h)
		var buf bytes.Buffer
		buf.WriteString("\x1b[H")
		lines := strings.Split(strings.TrimSuffix(frame, "\n"), "\n")
		for i, line := range lines {
			buf.WriteString(line)
			buf.WriteString("\x1b[K")
			if i < len(lines)-1 {
				buf.WriteString("\r\n")
			}
		}
		buf.WriteString("\x1b[J")
		_, _ = outFile.Write(buf.Bytes())
	}

	draw()

	for {
		select {
		case <-sigCh:
			return PickerResult{Action: ActionCancel}, nil
		case _, ok := <-resizeCh:
			if !ok {
				resizeCh = nil
				continue
			}
			draw()
		case ev, ok := <-events:
			if !ok {
				return PickerResult{Action: ActionCancel}, nil
			}
			res, done := model.HandleEvent(ev)
			if done {
				return res, nil
			}
			draw()
		}
	}
}

func (m *PickerModel) now() time.Time {
	if m.nowFn != nil {
		return m.nowFn()
	}
	return time.Now()
}

func (m *PickerModel) setStatus(msg string, isErr bool) {
	m.statusMsg = msg
	m.statusErr = isErr
	m.statusUntil = m.now().Add(4 * time.Second)
}

func (m *PickerModel) activeStatus() (string, bool) {
	if m.statusMsg == "" {
		return "", false
	}
	if !m.statusUntil.IsZero() && m.now().After(m.statusUntil) {
		m.statusMsg = ""
		m.statusErr = false
		return "", false
	}
	return m.statusMsg, m.statusErr
}

func (m *PickerModel) countByScope(s Scope) int {
	n := 0
	for _, t := range m.tasks {
		if m.matchesScope(t, s) {
			n++
		}
	}
	return n
}

func (m *PickerModel) matchesScope(t *state.Task, s Scope) bool {
	if t == nil {
		return false
	}
	switch s {
	case ScopeClosed:
		return t.Status == state.TaskStatusClosed
	case ScopeHere:
		return m.projectRoot != "" && t.Root == m.projectRoot && t.Status != state.TaskStatusArchived
	case ScopeActive:
		return t.Status == state.TaskStatusActive
	default:
		return true
	}
}

func (m *PickerModel) visibleTasks() []*state.Task {
	q := strings.ToLower(strings.TrimSpace(m.query))
	var out []*state.Task
	for _, t := range m.tasks {
		if !m.matchesScope(t, m.scope) {
			continue
		}
		if q != "" && !taskMatchesQuery(t, q) {
			continue
		}
		out = append(out, t)
	}
	return out
}

func taskMatchesQuery(t *state.Task, q string) bool {
	fields := []string{
		t.ID,
		t.Name,
		t.DisplayName(),
		filepath.Base(t.Root),
		t.Root,
		t.Status,
	}
	for _, p := range t.Panes {
		fields = append(fields, p.Alias, p.Harness, p.Model)
	}
	for _, f := range fields {
		if f != "" && strings.Contains(strings.ToLower(f), q) {
			return true
		}
	}
	return false
}

func (m *PickerModel) selectedTask() *state.Task {
	vis := m.visibleTasks()
	if len(vis) == 0 {
		return nil
	}
	m.clampSelection(len(vis))
	return vis[m.selected]
}

func (m *PickerModel) clampSelection(total int) {
	if total <= 0 {
		m.selected = 0
		m.scroll = 0
		return
	}
	if m.selected < 0 {
		m.selected = 0
	}
	if m.selected >= total {
		m.selected = total - 1
	}
	rows := m.listRows
	if rows <= 0 {
		rows = 10
	}
	if m.selected < m.scroll {
		m.scroll = m.selected
	}
	if m.selected >= m.scroll+rows {
		m.scroll = m.selected - rows + 1
	}
	if m.scroll < 0 {
		m.scroll = 0
	}
}

func (m *PickerModel) setScope(s Scope) {
	m.scope = s
	m.selected = 0
	m.scroll = 0
	m.clampSelection(len(m.visibleTasks()))
}

func (m *PickerModel) cycleScope(delta int) {
	next := (int(m.scope) + delta + 3) % 3
	m.setScope(Scope(next))
}

func (m *PickerModel) move(delta int) {
	vis := m.visibleTasks()
	if len(vis) == 0 {
		return
	}
	m.selected += delta
	m.clampSelection(len(vis))
}

// HandleEvent updates the model for one terminal event and returns (result, done).
func (m *PickerModel) HandleEvent(ev Event) (PickerResult, bool) {
	if ev.Kind == EventMouse {
		return m.handleMouse(ev)
	}
	if ev.Kind != EventKey {
		return PickerResult{}, false
	}

	if ev.Key == KeyCtrlC {
		return PickerResult{Action: ActionCancel}, true
	}

	switch m.mode {
	case modeSearch:
		return m.handleSearchKey(ev)
	case modeRename:
		return m.handleRenameKey(ev)
	case modeConfirmDelete:
		return m.handleConfirmDeleteKey(ev)
	default:
		return m.handleNormalKey(ev)
	}
}

func (m *PickerModel) handleSearchKey(ev Event) (PickerResult, bool) {
	switch ev.Key {
	case KeyEsc:
		if len(m.searchBuf) > 0 {
			m.searchBuf = nil
			m.query = ""
			m.clampSelection(len(m.visibleTasks()))
		}
		m.mode = modeNormal
	case KeyEnter:
		m.mode = modeNormal
	case KeyBackspace:
		if len(m.searchBuf) > 0 {
			m.searchBuf = m.searchBuf[:len(m.searchBuf)-1]
			m.query = string(m.searchBuf)
			m.selected = 0
			m.scroll = 0
			m.clampSelection(len(m.visibleTasks()))
		}
	case KeyUp:
		m.move(-1)
	case KeyDown:
		m.move(1)
	case KeyTab:
		m.cycleScope(1)
	case KeyShiftTab:
		m.cycleScope(-1)
	case KeyRune:
		if unicode.IsPrint(ev.Rune) {
			m.searchBuf = append(m.searchBuf, ev.Rune)
			m.query = string(m.searchBuf)
			m.selected = 0
			m.scroll = 0
			m.clampSelection(len(m.visibleTasks()))
		}
	}
	return PickerResult{}, false
}

func (m *PickerModel) handleRenameKey(ev Event) (PickerResult, bool) {
	switch ev.Key {
	case KeyEsc:
		m.mode = modeNormal
		m.renameBuf = nil
	case KeyBackspace:
		if len(m.renameBuf) > 0 {
			m.renameBuf = m.renameBuf[:len(m.renameBuf)-1]
		}
	case KeyEnter:
		t := m.selectedTask()
		newName := strings.TrimSpace(string(m.renameBuf))
		m.mode = modeNormal
		m.renameBuf = nil
		if t == nil || newName == "" {
			return PickerResult{}, false
		}
		if m.onRename != nil {
			updated, err := m.onRename(t.ID, newName)
			if err != nil {
				m.setStatus("Rename failed: "+err.Error(), true)
				return PickerResult{}, false
			}
			if updated != nil {
				m.replaceTask(updated)
			} else {
				t.Name = newName
				m.replaceTask(t)
			}
		} else {
			t.Name = newName
			m.replaceTask(t)
		}
		m.setStatus("Renamed to "+newName, false)
	case KeyRune:
		if unicode.IsPrint(ev.Rune) {
			m.renameBuf = append(m.renameBuf, ev.Rune)
		}
	}
	return PickerResult{}, false
}

func (m *PickerModel) handleConfirmDeleteKey(ev Event) (PickerResult, bool) {
	switch ev.Key {
	case KeyEsc:
		m.mode = modeNormal
		return PickerResult{}, false
	case KeyRune:
		switch unicode.ToLower(ev.Rune) {
		case 'y', 'd':
			m.mode = modeNormal
			return m.performDelete()
		case 'n', 'q':
			m.mode = modeNormal
		}
	}
	return PickerResult{}, false
}

func (m *PickerModel) handleNormalKey(ev Event) (PickerResult, bool) {
	switch ev.Key {
	case KeyEsc, KeyCtrlD:
		if m.query != "" {
			m.query = ""
			m.searchBuf = nil
			m.clampSelection(len(m.visibleTasks()))
			return PickerResult{}, false
		}
		return PickerResult{Action: ActionCancel}, true
	case KeyUp:
		m.move(-1)
	case KeyDown:
		m.move(1)
	case KeyHome:
		m.selected = 0
		m.clampSelection(len(m.visibleTasks()))
	case KeyEnd:
		vis := m.visibleTasks()
		m.selected = len(vis) - 1
		m.clampSelection(len(vis))
	case KeyPgUp:
		step := m.listRows - 1
		if step < 3 {
			step = 5
		}
		m.move(-step)
	case KeyPgDn:
		step := m.listRows - 1
		if step < 3 {
			step = 5
		}
		m.move(step)
	case KeyTab:
		m.cycleScope(1)
	case KeyShiftTab:
		m.cycleScope(-1)
	case KeyEnter:
		return m.triggerResume(false)
	case KeyRune:
		switch ev.Rune {
		case 'q', 'Q':
			return PickerResult{Action: ActionCancel}, true
		case 'j':
			m.move(1)
		case 'k':
			m.move(-1)
		case 'g':
			m.selected = 0
			m.clampSelection(len(m.visibleTasks()))
		case 'G':
			vis := m.visibleTasks()
			m.selected = len(vis) - 1
			m.clampSelection(len(vis))
		case '/':
			m.mode = modeSearch
			m.searchBuf = []rune(m.query)
		case 'f', 'F':
			return m.triggerResume(true)
		case 'r', 'R':
			m.startRename()
		case 'a', 'A':
			m.performArchive()
		case 'd', 'D':
			if m.selectedTask() != nil {
				m.mode = modeConfirmDelete
			}
		case '1':
			m.setScope(ScopeClosed)
		case '2':
			m.setScope(ScopeHere)
		case '3':
			m.setScope(ScopeAll)
		}
	}
	return PickerResult{}, false
}

func (m *PickerModel) handleMouse(ev Event) (PickerResult, bool) {
	switch ev.Mouse {
	case MouseWheelUp:
		m.move(-1)
		return PickerResult{}, false
	case MouseWheelDown:
		m.move(1)
		return PickerResult{}, false
	case MouseLeftPress:
		if m.mode == modeConfirmDelete {
			m.mode = modeNormal
		}
		for _, h := range m.scopeHits {
			if h.box.contains(ev.MouseX, ev.MouseY) {
				m.mode = modeNormal
				m.setScope(h.scope)
				return PickerResult{}, false
			}
		}
		if m.searchHit.contains(ev.MouseX, ev.MouseY) {
			m.mode = modeSearch
			m.searchBuf = []rune(m.query)
			return PickerResult{}, false
		}
		for _, b := range m.buttonHits {
			if b.box.contains(ev.MouseX, ev.MouseY) {
				switch b.action {
				case "resume":
					return m.triggerResume(false)
				case "fresh":
					return m.triggerResume(true)
				case "rename":
					m.startRename()
				case "archive":
					m.performArchive()
				case "delete":
					if m.selectedTask() != nil {
						m.mode = modeConfirmDelete
					}
				case "quit":
					return PickerResult{Action: ActionCancel}, true
				}
				return PickerResult{}, false
			}
		}
		for _, r := range m.rowHits {
			if r.box.contains(ev.MouseX, ev.MouseY) {
				m.mode = modeNormal
				m.selected = r.index
				m.clampSelection(len(m.visibleTasks()))
				now := m.now()
				if m.lastClickID == r.taskID && now.Sub(m.lastClickTime) <= 450*time.Millisecond {
					m.lastClickID = ""
					return PickerResult{Action: ActionResume, TaskID: r.taskID}, true
				}
				m.lastClickID = r.taskID
				m.lastClickTime = now
				return PickerResult{}, false
			}
		}
	}
	return PickerResult{}, false
}

func (m *PickerModel) triggerResume(fresh bool) (PickerResult, bool) {
	t := m.selectedTask()
	if t == nil {
		return PickerResult{}, false
	}
	act := ActionResume
	if fresh {
		act = ActionResumeFresh
	}
	return PickerResult{Action: act, TaskID: t.ID}, true
}

func (m *PickerModel) startRename() {
	t := m.selectedTask()
	if t == nil {
		return
	}
	m.mode = modeRename
	m.renameBuf = []rune(friendlyTaskLabel(t))
}

func (m *PickerModel) performArchive() {
	t := m.selectedTask()
	if t == nil {
		return
	}
	if t.Status == state.TaskStatusActive {
		m.setStatus("Cannot archive active task; close its tab first", true)
		return
	}
	if m.onArchive != nil {
		updated, err := m.onArchive(t.ID)
		if err != nil {
			m.setStatus("Archive failed: "+err.Error(), true)
			return
		}
		if updated != nil {
			m.replaceTask(updated)
		} else {
			t.Status = state.TaskStatusArchived
			m.replaceTask(t)
		}
	} else {
		t.Status = state.TaskStatusArchived
		m.replaceTask(t)
	}
	m.clampSelection(len(m.visibleTasks()))
	m.setStatus("Archived "+friendlyTaskLabel(t), false)
}

func (m *PickerModel) performDelete() (PickerResult, bool) {
	t := m.selectedTask()
	if t == nil {
		return PickerResult{}, false
	}
	if t.Status == state.TaskStatusActive {
		m.setStatus("Cannot delete active task; close its tab first", true)
		return PickerResult{}, false
	}
	if m.onDelete != nil {
		if err := m.onDelete(t.ID); err != nil {
			m.setStatus("Delete failed: "+err.Error(), true)
			return PickerResult{}, false
		}
	}
	var next []*state.Task
	for _, item := range m.tasks {
		if item.ID != t.ID {
			next = append(next, item)
		}
	}
	m.tasks = next
	m.clampSelection(len(m.visibleTasks()))
	m.setStatus("Deleted "+friendlyTaskLabel(t), false)
	return PickerResult{}, false
}

func (m *PickerModel) replaceTask(updated *state.Task) {
	for i := range m.tasks {
		if m.tasks[i].ID == updated.ID {
			m.tasks[i] = cloneTask(updated)
			return
		}
	}
}

func friendlyTaskLabel(t *state.Task) string {
	if t == nil {
		return ""
	}
	if t.Name != "" && !strings.HasPrefix(t.Name, "window-") {
		return t.Name
	}
	if t.Name != "" && t.Name != t.ID && !strings.HasPrefix(t.Name, "window-") {
		return t.Name
	}
	proj := filepath.Base(t.Root)
	if proj == "" || proj == "." {
		proj = "task"
	}
	return proj + " · " + shortTaskID(t.ID)
}

func shortTaskID(id string) string {
	s := strings.TrimPrefix(id, "window-")
	if len(s) > 10 {
		return s[:8]
	}
	return s
}

// ANSI styling helpers.
const (
	aReset    = "\x1b[0m"
	aBold     = "\x1b[1m"
	aDim      = "\x1b[2m"
	aCyan     = "\x1b[38;5;45m"
	aGreen    = "\x1b[38;5;78m"
	aYellow   = "\x1b[38;5;221m"
	aRed      = "\x1b[38;5;203m"
	aMuted    = "\x1b[38;5;244m"
	aBorder   = "\x1b[38;5;240m"
	aSelBG    = "\x1b[48;5;24m"
	aSelFG    = "\x1b[38;5;255m"
	aPillBG   = "\x1b[48;5;31m"
	aPillFG   = "\x1b[38;5;255m"
	aSearchBG = "\x1b[48;5;236m"
	aBtnBG    = "\x1b[48;5;238m"
)

func wrapStyle(code, s string) string {
	if s == "" {
		return ""
	}
	return code + s + aReset
}

// Render builds the complete TUI frame strictly bounded to (width, height)
// and updates all mouse hit-test regions to match rendered coordinates.
func (m *PickerModel) Render(width, height int) string {
	if width < 40 {
		width = 40
	}
	if height < 12 {
		height = 12
	}

	m.scopeHits = nil
	m.rowHits = nil
	m.buttonHits = nil
	m.searchHit = rect{}

	var lines []string

	// Row 1: Header with title and clickable scope pills.
	headerLine := m.renderHeader(width, 1)
	lines = append(lines, headerLine)

	// Row 2: Live search bar.
	searchLine := m.renderSearch(width, 2)
	lines = append(lines, searchLine)

	// Reserve bottom 2 lines: status/prompt line + clickable action footer.
	bodyHeight := height - 4
	if bodyHeight < 6 {
		bodyHeight = 6
	}
	bodyStartRow := 3

	vis := m.visibleTasks()
	splitMode := width >= 76

	if splitMode {
		leftW := width * 52 / 100
		if leftW < 38 {
			leftW = 38
		}
		rightW := width - leftW - 1 // 1-column gap
		if rightW < 28 {
			splitMode = false
		} else {
			m.listRows = bodyHeight - 2
			if m.listRows < 1 {
				m.listRows = 1
			}
			m.clampSelection(len(vis))
			leftLines := m.renderListPanel(vis, leftW, bodyHeight, 1, bodyStartRow)
			rightLines := m.renderPreviewPanel(m.selectedTask(), rightW, bodyHeight)
			for i := 0; i < bodyHeight; i++ {
				lines = append(lines, leftLines[i]+" "+rightLines[i])
			}
		}
	}

	if !splitMode {
		listH := bodyHeight - 5
		if listH < 4 {
			listH = bodyHeight
		}
		m.listRows = listH - 2
		if m.listRows < 1 {
			m.listRows = 1
		}
		m.clampSelection(len(vis))
		listLines := m.renderListPanel(vis, width, listH, 1, bodyStartRow)
		lines = append(lines, listLines...)
		prevH := bodyHeight - listH
		if prevH >= 3 {
			prevLines := m.renderPreviewPanel(m.selectedTask(), width, prevH)
			lines = append(lines, prevLines...)
		}
	}

	// Status / inline prompt row.
	lines = append(lines, m.renderPromptOrStatus(width))

	// Footer clickable action buttons row.
	footerRow := len(lines) + 1
	lines = append(lines, m.renderFooter(width, footerRow))

	if len(lines) > height {
		lines = lines[:height]
	}
	for i, l := range lines {
		if displayWidth(stripANSI(l)) > width {
			lines[i] = truncateWidth(stripANSI(l), width)
		}
	}
	return strings.Join(lines, "\n") + "\n"
}

func (m *PickerModel) renderHeader(width, row int) string {
	titlePlain := " ◆ REX-ADE "
	subPlain := "Resume "
	left := wrapStyle(aBold+aCyan, titlePlain) + wrapStyle(aMuted, subPlain)
	x := displayWidth(titlePlain) + displayWidth(subPlain) + 1

	scopes := []struct {
		s     Scope
		label string
	}{
		{ScopeClosed, fmt.Sprintf(" Closed %d ", m.countByScope(ScopeClosed))},
		{ScopeHere, fmt.Sprintf(" This Dir %d ", m.countByScope(ScopeHere))},
		{ScopeAll, fmt.Sprintf(" All %d ", m.countByScope(ScopeAll))},
	}

	var b strings.Builder
	b.WriteString(left)
	for _, sc := range scopes {
		pw := displayWidth(sc.label)
		if x+pw-1 > width {
			break
		}
		if m.scope == sc.s {
			b.WriteString(wrapStyle(aBold+aPillBG+aPillFG, sc.label))
		} else {
			b.WriteString(wrapStyle(aMuted, sc.label))
		}
		m.scopeHits = append(m.scopeHits, hitScope{
			box:   rect{x1: x, y1: row, x2: x + pw - 1, y2: row},
			scope: sc.s,
		})
		x += pw
		if x <= width {
			b.WriteByte(' ')
			x++
		}
	}
	used := x - 1
	if used < width {
		hint := "Tab:scope  "
		hw := displayWidth(hint)
		if width-used >= hw {
			b.WriteString(strings.Repeat(" ", width-used-hw))
			b.WriteString(wrapStyle(aDim+aMuted, hint))
		} else {
			b.WriteString(strings.Repeat(" ", width-used))
		}
	}
	return b.String()
}

func (m *PickerModel) renderSearch(width, row int) string {
	m.searchHit = rect{x1: 1, y1: row, x2: width, y2: row}
	prefix := " / "
	var body string
	if m.mode == modeSearch {
		body = string(m.searchBuf) + "▏"
	} else if m.query != "" {
		body = m.query
	} else {
		body = "Search tasks, projects, @roles... (press / or click)"
	}
	inner := width - displayWidth(prefix)
	if inner < 0 {
		inner = 0
	}
	shown := padRightWidth(truncateWidth(body, inner), inner)
	if m.mode == modeSearch {
		return wrapStyle(aSearchBG+aCyan+aBold, prefix) + wrapStyle(aSearchBG+aSelFG, shown)
	}
	if m.query != "" {
		return wrapStyle(aSearchBG+aCyan, prefix) + wrapStyle(aSearchBG+aSelFG, shown)
	}
	return wrapStyle(aSearchBG+aMuted, prefix+shown)
}

func (m *PickerModel) renderListPanel(vis []*state.Task, width, height, startX, startY int) []string {
	innerW := width - 2
	if innerW < 10 {
		innerW = 10
	}
	rows := height - 2
	if rows < 1 {
		rows = 1
	}
	m.listBox = rect{x1: startX, y1: startY, x2: startX + width - 1, y2: startY + height - 1}

	title := fmt.Sprintf(" Tasks (%d) ", len(vis))
	if len(vis) > rows {
		title = fmt.Sprintf(" Tasks (%d-%d/%d) ", m.scroll+1, minInt(m.scroll+rows, len(vis)), len(vis))
	}
	topDashes := innerW - 1 - displayWidth(title)
	var out []string
	if topDashes >= 0 {
		out = append(out, wrapStyle(aBorder, "╭─")+wrapStyle(aBold+aCyan, title)+wrapStyle(aBorder, strings.Repeat("─", topDashes)+"╮"))
	} else {
		out = append(out, wrapStyle(aBorder, "╭"+strings.Repeat("─", innerW)+"╮"))
	}

	for i := 0; i < rows; i++ {
		idx := m.scroll + i
		screenY := startY + 1 + i
		if idx >= len(vis) {
			if len(vis) == 0 && i == rows/2-1 {
				empty := "No matching tasks"
				if m.scope == ScopeClosed && m.countByScope(ScopeAll) > 0 {
					empty = "No closed tasks — press Tab for All"
				} else if m.scope == ScopeActive && m.countByScope(ScopeAll) > 0 {
					empty = "No active tasks"
				}
				pad := (innerW - displayWidth(empty)) / 2
				if pad < 0 {
					pad = 0
				}
				line := padRightWidth(strings.Repeat(" ", pad)+truncateWidth(empty, innerW), innerW)
				out = append(out, wrapStyle(aBorder, "│")+wrapStyle(aMuted, line)+wrapStyle(aBorder, "│"))
				continue
			}
			out = append(out, wrapStyle(aBorder, "│")+strings.Repeat(" ", innerW)+wrapStyle(aBorder, "│"))
			continue
		}

		t := vis[idx]
		selected := idx == m.selected
		rowText := formatListRow(t, m.projectRoot, innerW, selected)
		out = append(out, wrapStyle(aBorder, "│")+rowText+wrapStyle(aBorder, "│"))
		m.rowHits = append(m.rowHits, hitRow{
			box:    rect{x1: startX + 1, y1: screenY, x2: startX + width - 2, y2: screenY},
			taskID: t.ID,
			index:  idx,
		})
	}

	out = append(out, wrapStyle(aBorder, "╰"+strings.Repeat("─", innerW)+"╯"))
	return out
}

func formatListRow(t *state.Task, projectRoot string, innerW int, selected bool) string {
	cursor := "  "
	if selected {
		cursor = "▸ "
	}
	glyph, glyphStyle := statusGlyph(t.Status)
	linked, total := t.LinkedSessionCount()
	meta := fmt.Sprintf("%dp %d/%ds", t.ActivePaneCount(), linked, total)
	if !t.UpdatedAt.IsZero() && innerW >= 46 {
		meta += " " + t.UpdatedAt.Local().Format("01-02 15:04")
	}
	label := friendlyTaskLabel(t)
	badge := ""
	if projectRoot != "" && t.Root == projectRoot {
		badge = " ★"
	}

	// Calculate available width for label + badge.
	fixed := displayWidth(cursor) + displayWidth(glyph) + 1 + 1 + displayWidth(meta) + 1
	nameSpace := innerW - fixed
	if nameSpace < 6 {
		nameSpace = 6
	}
	fullLabel := label + badge
	if displayWidth(fullLabel) > nameSpace {
		if displayWidth(label) > nameSpace {
			fullLabel = truncateWidth(label, nameSpace)
		} else {
			fullLabel = label
		}
	}
	pad := innerW - (displayWidth(cursor) + displayWidth(glyph) + 1 + displayWidth(fullLabel) + displayWidth(meta) + 1)
	if pad < 1 {
		pad = 1
	}

	plain := cursor + glyph + " " + fullLabel + strings.Repeat(" ", pad) + meta + " "
	if displayWidth(plain) > innerW {
		plain = truncateWidth(plain, innerW)
	}
	plain = padRightWidth(plain, innerW)

	if selected {
		return wrapStyle(aSelBG+aBold+aSelFG, plain)
	}
	// Non-selected styled version preserving exact column alignment.
	styled := cursor + wrapStyle(glyphStyle, glyph) + " " + fullLabel + strings.Repeat(" ", pad) + wrapStyle(aMuted, meta) + " "
	if displayWidth(stripANSI(styled)) > innerW {
		return padRightWidth(truncateWidth(plain, innerW), innerW)
	}
	return styled + strings.Repeat(" ", innerW-displayWidth(stripANSI(styled)))
}

func statusGlyph(status string) (string, string) {
	switch status {
	case state.TaskStatusActive:
		return "◉", aGreen
	case state.TaskStatusClosed:
		return "●", aCyan
	default:
		return "○", aMuted
	}
}

func (m *PickerModel) renderPreviewPanel(t *state.Task, width, height int) []string {
	innerW := width - 2
	if innerW < 10 {
		innerW = 10
	}
	rows := height - 2
	if rows < 1 {
		rows = 1
	}

	title := " Preview "
	topDashes := innerW - 1 - displayWidth(title)
	var out []string
	if topDashes >= 0 {
		out = append(out, wrapStyle(aBorder, "╭─")+wrapStyle(aBold+aCyan, title)+wrapStyle(aBorder, strings.Repeat("─", topDashes)+"╮"))
	} else {
		out = append(out, wrapStyle(aBorder, "╭"+strings.Repeat("─", innerW)+"╮"))
	}

	var content []string
	if t == nil {
		content = append(content, wrapStyle(aMuted, "Select a task to inspect details"))
	} else {
		glyph, gStyle := statusGlyph(t.Status)
		content = append(content, wrapStyle(aBold, truncateWidth(" "+friendlyTaskLabel(t), innerW)))
		content = append(content, " "+wrapStyle(gStyle, glyph+" "+strings.ToUpper(t.Status))+wrapStyle(aMuted, truncateWidth("  id: "+t.ID, innerW-12)))

		if rows >= 6 {
			content = append(content, "")
			proj := filepath.Base(t.Root)
			content = append(content, wrapStyle(aMuted, " Project  ")+truncateWidth(proj, innerW-10))
			content = append(content, wrapStyle(aMuted, " Path     ")+truncateWidth(t.Root, innerW-10))

			boardState := "off"
			if t.Layout.ShowBoard {
				ratio := t.Layout.BoardRatio
				if ratio <= 0 {
					ratio = 16
				}
				boardState = fmt.Sprintf("on (%d%%)", ratio)
			}
			teamState := m.taskTeamState(t)
			content = append(content, wrapStyle(aMuted, " Layout   ")+truncateWidth("board "+boardState+" · team "+teamState, innerW-10))

			if !t.ClosedAt.IsZero() {
				content = append(content, wrapStyle(aMuted, " Closed   ")+t.ClosedAt.Local().Format("2006-01-02 15:04:05"))
			} else if !t.UpdatedAt.IsZero() {
				content = append(content, wrapStyle(aMuted, " Updated  ")+t.UpdatedAt.Local().Format("2006-01-02 15:04:05"))
			}
			if t.ResumeCount > 0 {
				content = append(content, wrapStyle(aMuted, " Resumed  ")+fmt.Sprintf("%d time(s)", t.ResumeCount))
			}

			content = append(content, "")
			linked, total := t.LinkedSessionCount()
			content = append(content, wrapStyle(aBold, fmt.Sprintf(" Panes (%d alive, %d/%d sessions)", t.ActivePaneCount(), linked, total)))
			for _, p := range t.Panes {
				icon := "•"
				if p.Lead {
					icon = "★"
				}
				sess := "fresh"
				sessStyle := aMuted
				if p.AgentSessionID != "" {
					sess = "✓ " + shortSessionID(p.AgentSessionID)
					sessStyle = aGreen
				}
				if p.Closed {
					line := fmt.Sprintf("  %s %s (%s) [closed]", icon, p.Alias, p.Harness)
					content = append(content, wrapStyle(aDim+aMuted, truncateWidth(line, innerW)))
					continue
				}
				head := fmt.Sprintf("  %s %s ", icon, p.Alias)
				mid := p.Harness
				if p.Model != "" && p.Model != "default" {
					mid += "/" + p.Model
				}
				sep := " · "
				avail := innerW - displayWidth(head) - displayWidth(sep) - displayWidth(sess)
				if avail < 4 {
					line := fmt.Sprintf("  %s %s %s %s", icon, p.Alias, p.Harness, sess)
					content = append(content, truncateWidth(line, innerW))
				} else {
					content = append(content, head+wrapStyle(aMuted, truncateWidth(mid, avail))+wrapStyle(aMuted, sep)+wrapStyle(sessStyle, sess))
				}
			}
		} else {
			// Compact single-column preview.
			proj := filepath.Base(t.Root)
			content = append(content, wrapStyle(aMuted, " ")+truncateWidth(proj+" · "+t.Root, innerW-1))
		}
	}

	for i := 0; i < rows; i++ {
		if i < len(content) {
			line := content[i]
			dw := displayWidth(stripANSI(line))
			if dw > innerW {
				line = truncateWidth(stripANSI(line), innerW)
				dw = displayWidth(line)
			}
			out = append(out, wrapStyle(aBorder, "│")+line+strings.Repeat(" ", innerW-dw)+wrapStyle(aBorder, "│"))
		} else {
			out = append(out, wrapStyle(aBorder, "│")+strings.Repeat(" ", innerW)+wrapStyle(aBorder, "│"))
		}
	}
	out = append(out, wrapStyle(aBorder, "╰"+strings.Repeat("─", innerW)+"╯"))
	return out
}

func (m *PickerModel) taskTeamState(t *state.Task) string {
	if t == nil {
		return "blank"
	}
	projectKey := t.Project
	if projectKey == "" && t.Root != "" {
		projectKey = config.ProjectKey(t.Root)
	}
	resolved, err := team.Resolve(team.ResolveOptions{
		Paths:        m.paths,
		ProjectKey:   projectKey,
		TaskID:       t.ID,
		TaskTeamFile: t.TeamFile,
	})
	if err == nil && resolved.Exists {
		return string(resolved.Scope)
	}
	return "blank"
}

func (m *PickerModel) renderPromptOrStatus(width int) string {
	switch m.mode {
	case modeRename:
		prompt := " Rename: "
		body := string(m.renameBuf) + "▏  (Enter save · Esc cancel)"
		return wrapStyle(aBold+aCyan, prompt) + truncateWidth(body, width-displayWidth(prompt))
	case modeConfirmDelete:
		name := ""
		if t := m.selectedTask(); t != nil {
			name = friendlyTaskLabel(t)
		}
		msg := fmt.Sprintf(" Delete %q? Press y/d to confirm, Esc to cancel", name)
		return wrapStyle(aBold+aRed, truncateWidth(msg, width))
	}
	if msg, isErr := m.activeStatus(); msg != "" {
		style := aGreen
		if isErr {
			style = aRed
		}
		return wrapStyle(style, truncateWidth(" "+msg, width))
	}
	return wrapStyle(aDim+aMuted, truncateWidth(" ↑↓/jk or click/scroll to select · double-click or Enter to resume", width))
}

func (m *PickerModel) renderFooter(width, row int) string {
	buttons := []struct {
		action string
		label  string
		style  string
	}{
		{"resume", " ↵ Resume ", aBold + aPillBG + aPillFG},
		{"fresh", " f Fresh ", aBtnBG + aSelFG},
		{"rename", " r Rename ", aBtnBG + aSelFG},
		{"archive", " a Archive ", aBtnBG + aSelFG},
		{"delete", " d Delete ", aBtnBG + aRed},
		{"quit", " q Quit ", aBtnBG + aMuted},
	}

	var b strings.Builder
	x := 1
	for _, btn := range buttons {
		bw := displayWidth(btn.label)
		if x+bw-1 > width {
			break
		}
		b.WriteString(wrapStyle(btn.style, btn.label))
		m.buttonHits = append(m.buttonHits, hitButton{
			box:    rect{x1: x, y1: row, x2: x + bw - 1, y2: row},
			action: btn.action,
		})
		x += bw
		if x <= width {
			b.WriteByte(' ')
			x++
		}
	}
	return b.String()
}

func shortSessionID(id string) string {
	if len(id) <= 10 {
		return id
	}
	if strings.Contains(id, string(filepath.Separator)) {
		return filepath.Base(id)
	}
	return id[:8] + "…"
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// Terminal width & ANSI helpers.
func stripANSI(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	inEsc := false
	for i := 0; i < len(s); i++ {
		if inEsc {
			if (s[i] >= 'A' && s[i] <= 'Z') || (s[i] >= 'a' && s[i] <= 'z') {
				inEsc = false
			}
			continue
		}
		if s[i] == '\x1b' && i+1 < len(s) && s[i+1] == '[' {
			inEsc = true
			i++
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func runeDisplayWidth(r rune) int {
	if r == 0 || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Cf, r) {
		return 0
	}
	if r < 0x20 || (r >= 0x7f && r < 0xa0) {
		return 0
	}
	if isWideRune(r) {
		return 2
	}
	return 1
}

func isWideRune(r rune) bool {
	return (r >= 0x1100 && r <= 0x115f) ||
		(r >= 0x2329 && r <= 0x232a) ||
		(r >= 0x2e80 && r <= 0x303e) ||
		(r >= 0x3040 && r <= 0x33bf) ||
		(r >= 0x3400 && r <= 0x4dbf) ||
		(r >= 0x4e00 && r <= 0xa4cf) ||
		(r >= 0xac00 && r <= 0xd7a3) ||
		(r >= 0xf900 && r <= 0xfaff) ||
		(r >= 0xfe10 && r <= 0xfe19) ||
		(r >= 0xfe30 && r <= 0xfe6f) ||
		(r >= 0xff00 && r <= 0xff60) ||
		(r >= 0xffe0 && r <= 0xffe6) ||
		(r >= 0x20000 && r <= 0x2fffd) ||
		(r >= 0x30000 && r <= 0x3fffd)
}

func displayWidth(s string) int {
	w := 0
	for _, r := range s {
		w += runeDisplayWidth(r)
	}
	return w
}

func truncateWidth(s string, maxCols int) string {
	if maxCols <= 0 {
		return ""
	}
	if displayWidth(s) <= maxCols {
		return s
	}
	if maxCols == 1 {
		return "…"
	}
	target := maxCols - 1
	var b strings.Builder
	cur := 0
	for _, r := range s {
		rw := runeDisplayWidth(r)
		if cur+rw > target {
			break
		}
		b.WriteRune(r)
		cur += rw
	}
	b.WriteRune('…')
	return b.String()
}

func padRightWidth(s string, cols int) string {
	w := displayWidth(s)
	if w >= cols {
		return s
	}
	return s + strings.Repeat(" ", cols-w)
}
