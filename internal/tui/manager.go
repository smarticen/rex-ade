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

// ManagerTab identifies the active tab of the unified manager TUI.
type ManagerTab int

const (
	TabTasks ManagerTab = iota
	TabProjects
)

// ManagerOptions configures the unified interactive manager TUI.
type ManagerOptions struct {
	Tasks         []*state.Task
	Projects      []config.ProjectRecord
	Paths         config.Paths
	ProjectRoot   string
	InitialTab    ManagerTab
	InitialScope  Scope
	InitialStatus string
	OnRename      func(taskID, newName string) (*state.Task, error)
	OnArchive     func(taskID string) (*state.Task, error)
	OnDelete      func(taskID string) error
	OnForget      func(projectKey string) error
	In            *os.File
	Out           *os.File
}

// ManagerAction is the outcome returned by RunManager.
type ManagerAction int

const (
	ManagerCancel ManagerAction = iota
	ManagerResume
	ManagerResumeFresh
	ManagerOpenProject
)

// ManagerResult describes the user's final selection in the manager TUI.
type ManagerResult struct {
	Action      ManagerAction
	TaskID      string
	ProjectKey  string
	ProjectRoot string
}

type projInputMode int

const (
	projModeNormal projInputMode = iota
	projModeConfirmForget
)

type hitTab struct {
	box rect
	tab ManagerTab
}

type hitProjectRow struct {
	box   rect
	key   string
	root  string
	index int
}

// ManagerModel holds the pure state of the unified manager TUI.
// It embeds the existing PickerModel for all Tasks-tab state and behavior.
type ManagerModel struct {
	*PickerModel

	tab      ManagerTab
	paths    config.Paths
	onForget func(projectKey string) error

	// Projects tab state.
	projects          []config.ProjectRecord
	selectedProject   int
	projectScroll     int
	projectListRows   int
	projMode          projInputMode
	lastProjClickKey  string
	lastProjClickTime time.Time

	// Hit-test regions populated by Render().
	tabHits           []hitTab
	projectRowHits    []hitProjectRow
	projectButtonHits []hitButton
}

// NewManagerModel creates a ManagerModel ready for rendering and event handling.
func NewManagerModel(opts ManagerOptions) *ManagerModel {
	pm := NewPickerModel(PickerOptions{
		Tasks:        opts.Tasks,
		Paths:        opts.Paths,
		ProjectRoot:  opts.ProjectRoot,
		InitialScope: opts.InitialScope,
		OnRename:     opts.OnRename,
		OnArchive:    opts.OnArchive,
		OnDelete:     opts.OnDelete,
	})
	projects := make([]config.ProjectRecord, 0, len(opts.Projects))
	for _, rec := range opts.Projects {
		if len(rec.Repos) > 0 {
			cp := rec
			cp.Repos = append([]string(nil), rec.Repos...)
			rec = cp
		}
		projects = append(projects, rec)
	}
	tab := opts.InitialTab
	if tab != TabTasks && tab != TabProjects {
		tab = TabTasks
	}
	m := &ManagerModel{
		PickerModel: pm,
		tab:         tab,
		paths:       opts.Paths,
		onForget:    opts.OnForget,
		projects:    projects,
	}
	if opts.InitialStatus != "" {
		m.setStatus(opts.InitialStatus, true)
	}
	return m
}

// RunManager runs the full-screen unified manager TUI on a terminal.
func RunManager(opts ManagerOptions) (ManagerResult, error) {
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
		return ManagerResult{}, err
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

	model := NewManagerModel(opts)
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
			return ManagerResult{Action: ManagerCancel}, nil
		case _, ok := <-resizeCh:
			if !ok {
				resizeCh = nil
				continue
			}
			draw()
		case ev, ok := <-events:
			if !ok {
				return ManagerResult{Action: ManagerCancel}, nil
			}
			res, done := model.HandleEvent(ev)
			if done {
				return res, nil
			}
			draw()
		}
	}
}

func mapPickerResult(pr PickerResult) ManagerResult {
	mr := ManagerResult{TaskID: pr.TaskID}
	switch pr.Action {
	case ActionResume:
		mr.Action = ManagerResume
	case ActionResumeFresh:
		mr.Action = ManagerResumeFresh
	default:
		mr.Action = ManagerCancel
	}
	return mr
}

// HandleEvent updates the model for one terminal event and returns (result, done).
func (m *ManagerModel) HandleEvent(ev Event) (ManagerResult, bool) {
	if ev.Kind == EventKey && ev.Key == KeyCtrlC {
		return ManagerResult{Action: ManagerCancel}, true
	}
	if ev.Kind == EventMouse && ev.Mouse == MouseLeftPress {
		for _, h := range m.tabHits {
			if h.box.contains(ev.MouseX, ev.MouseY) {
				m.switchTab(h.tab)
				return ManagerResult{}, false
			}
		}
	}
	switch ev.Kind {
	case EventMouse:
		if m.tab == TabProjects {
			return m.handleProjectsMouse(ev)
		}
		return m.handleTasksMouse(ev)
	case EventKey:
		if m.tab == TabProjects {
			return m.handleProjectsKey(ev)
		}
		return m.handleTasksKey(ev)
	}
	return ManagerResult{}, false
}

// --- Tasks tab event handling ---

func (m *ManagerModel) handleTasksKey(ev Event) (ManagerResult, bool) {
	pm := m.PickerModel
	if ev.Key == KeyTab || ev.Key == KeyShiftTab {
		if pm.mode == modeNormal || pm.mode == modeSearch {
			if ev.Key == KeyTab {
				m.cycleScope4(1)
			} else {
				m.cycleScope4(-1)
			}
			return ManagerResult{}, false
		}
	}
	if pm.mode == modeNormal && ev.Key == KeyRune {
		switch ev.Rune {
		case '4':
			pm.setScope(ScopeActive)
			return ManagerResult{}, false
		case 'p', 'P':
			m.switchTab(TabProjects)
			return ManagerResult{}, false
		case 't', 'T':
			// Already on the Tasks tab.
			return ManagerResult{}, false
		}
	}
	pr, done := pm.HandleEvent(ev)
	if done {
		return mapPickerResult(pr), true
	}
	return ManagerResult{}, false
}

func (m *ManagerModel) handleTasksMouse(ev Event) (ManagerResult, bool) {
	if ev.Mouse == MouseLeftPress {
		// Active scope pill and other scope pills are recorded in scopeHits by
		// the manager header; PickerModel.handleMouse resolves them.
		for _, h := range m.scopeHits {
			if h.box.contains(ev.MouseX, ev.MouseY) {
				m.PickerModel.mode = modeNormal
				m.PickerModel.setScope(h.scope)
				return ManagerResult{}, false
			}
		}
	}
	pr, done := m.PickerModel.HandleEvent(ev)
	if done {
		return mapPickerResult(pr), true
	}
	return ManagerResult{}, false
}

func (m *ManagerModel) cycleScope4(delta int) {
	next := (int(m.PickerModel.scope) + delta + 4) % 4
	m.PickerModel.setScope(Scope(next))
}

// --- Projects tab event handling ---

func (m *ManagerModel) switchTab(tab ManagerTab) {
	if m.tab == tab {
		return
	}
	m.tab = tab
	m.projMode = projModeNormal
	if tab == TabProjects {
		m.PickerModel.mode = modeNormal
		m.PickerModel.renameBuf = nil
		m.clampProjectSelection()
	}
}

func (m *ManagerModel) clampProjectSelection() {
	total := len(m.projects)
	if total <= 0 {
		m.selectedProject = 0
		m.projectScroll = 0
		return
	}
	if m.selectedProject < 0 {
		m.selectedProject = 0
	}
	if m.selectedProject >= total {
		m.selectedProject = total - 1
	}
	rows := m.projectListRows
	if rows <= 0 {
		rows = 10
	}
	if m.selectedProject < m.projectScroll {
		m.projectScroll = m.selectedProject
	}
	if m.selectedProject >= m.projectScroll+rows {
		m.projectScroll = m.selectedProject - rows + 1
	}
	if m.projectScroll < 0 {
		m.projectScroll = 0
	}
	maxScroll := total - rows
	if maxScroll < 0 {
		maxScroll = 0
	}
	if m.projectScroll > maxScroll {
		m.projectScroll = maxScroll
	}
}

func (m *ManagerModel) moveProject(delta int) {
	if len(m.projects) == 0 {
		return
	}
	m.selectedProject += delta
	m.clampProjectSelection()
}

func (m *ManagerModel) selectedProjectRec() *config.ProjectRecord {
	if len(m.projects) == 0 {
		m.selectedProject = 0
		return nil
	}
	m.clampProjectSelection()
	return &m.projects[m.selectedProject]
}

func (m *ManagerModel) openProjectResult(rec config.ProjectRecord) ManagerResult {
	return ManagerResult{Action: ManagerOpenProject, ProjectKey: rec.Key, ProjectRoot: rec.Root}
}

func (m *ManagerModel) handleProjectsKey(ev Event) (ManagerResult, bool) {
	if m.projMode == projModeConfirmForget {
		switch ev.Key {
		case KeyEsc:
			m.projMode = projModeNormal
		case KeyRune:
			switch unicode.ToLower(ev.Rune) {
			case 'y', 'd':
				m.projMode = projModeNormal
				m.performForget()
			case 'n', 'q':
				m.projMode = projModeNormal
			}
		}
		return ManagerResult{}, false
	}

	switch ev.Key {
	case KeyEsc, KeyCtrlD:
		return ManagerResult{Action: ManagerCancel}, true
	case KeyUp:
		m.moveProject(-1)
	case KeyDown:
		m.moveProject(1)
	case KeyHome:
		m.selectedProject = 0
		m.clampProjectSelection()
	case KeyEnd:
		m.selectedProject = len(m.projects) - 1
		m.clampProjectSelection()
	case KeyPgUp:
		step := m.projectListRows - 1
		if step < 3 {
			step = 5
		}
		m.moveProject(-step)
	case KeyPgDn:
		step := m.projectListRows - 1
		if step < 3 {
			step = 5
		}
		m.moveProject(step)
	case KeyEnter:
		if rec := m.selectedProjectRec(); rec != nil {
			return m.openProjectResult(*rec), true
		}
	case KeyRune:
		switch ev.Rune {
		case 'q', 'Q':
			return ManagerResult{Action: ManagerCancel}, true
		case 'j':
			m.moveProject(1)
		case 'k':
			m.moveProject(-1)
		case 'g':
			m.selectedProject = 0
			m.clampProjectSelection()
		case 'G':
			m.selectedProject = len(m.projects) - 1
			m.clampProjectSelection()
		case 'o', 'O':
			if rec := m.selectedProjectRec(); rec != nil {
				return m.openProjectResult(*rec), true
			}
		case 'f', 'F', 'x', 'X':
			if m.selectedProjectRec() != nil {
				m.projMode = projModeConfirmForget
			}
		case 't', 'T':
			m.switchTab(TabTasks)
		case 'p', 'P':
			// Already on the Projects tab.
		}
	}
	return ManagerResult{}, false
}

func (m *ManagerModel) handleProjectsMouse(ev Event) (ManagerResult, bool) {
	switch ev.Mouse {
	case MouseWheelUp:
		m.moveProject(-1)
		return ManagerResult{}, false
	case MouseWheelDown:
		m.moveProject(1)
		return ManagerResult{}, false
	case MouseLeftPress:
		if m.projMode == projModeConfirmForget {
			m.projMode = projModeNormal
		}
		for _, b := range m.projectButtonHits {
			if b.box.contains(ev.MouseX, ev.MouseY) {
				switch b.action {
				case "open":
					if rec := m.selectedProjectRec(); rec != nil {
						return m.openProjectResult(*rec), true
					}
				case "forget":
					if m.selectedProjectRec() != nil {
						m.projMode = projModeConfirmForget
					}
				case "quit":
					return ManagerResult{Action: ManagerCancel}, true
				}
				return ManagerResult{}, false
			}
		}
		for _, r := range m.projectRowHits {
			if r.box.contains(ev.MouseX, ev.MouseY) {
				m.projMode = projModeNormal
				m.selectedProject = r.index
				m.clampProjectSelection()
				now := m.PickerModel.now()
				if m.lastProjClickKey == r.key && now.Sub(m.lastProjClickTime) <= 450*time.Millisecond {
					m.lastProjClickKey = ""
					return ManagerResult{Action: ManagerOpenProject, ProjectKey: r.key, ProjectRoot: r.root}, true
				}
				m.lastProjClickKey = r.key
				m.lastProjClickTime = now
				return ManagerResult{}, false
			}
		}
	}
	return ManagerResult{}, false
}

func (m *ManagerModel) performForget() {
	rec := m.selectedProjectRec()
	if rec == nil {
		return
	}
	key := rec.Key
	name := projectFriendlyName(*rec)
	if m.onForget != nil {
		if err := m.onForget(key); err != nil {
			m.setStatus("Forget failed: "+err.Error(), true)
			return
		}
	}
	next := make([]config.ProjectRecord, 0, len(m.projects))
	for _, p := range m.projects {
		if p.Key != key {
			next = append(next, p)
		}
	}
	m.projects = next
	m.lastProjClickKey = ""
	m.clampProjectSelection()
	m.setStatus("Forgot "+name, false)
}

// --- Rendering ---

// Render builds the complete TUI frame strictly bounded to (width, height)
// and updates all mouse hit-test regions to match rendered coordinates.
func (m *ManagerModel) Render(width, height int) string {
	if width < 40 {
		width = 40
	}
	if height < 12 {
		height = 12
	}
	if m.tab == TabProjects {
		return m.renderProjects(width, height)
	}
	return m.renderTasks(width, height)
}

func finalizeFrame(lines []string, width, height int) string {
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

func (m *ManagerModel) renderTasksHeader(width, row int) string {
	pm := m.PickerModel
	titlePlain := " ◆ REX-ADE "
	var b strings.Builder
	b.WriteString(wrapStyle(aBold+aCyan, titlePlain))
	x := displayWidth(titlePlain) + 1
	x = m.renderTabs(&b, width, row, x)

	scopes := []struct {
		s     Scope
		label string
	}{
		{ScopeClosed, fmt.Sprintf(" Closed %d ", pm.countByScope(ScopeClosed))},
		{ScopeHere, fmt.Sprintf(" This Dir %d ", pm.countByScope(ScopeHere))},
		{ScopeAll, fmt.Sprintf(" All %d ", pm.countByScope(ScopeAll))},
		{ScopeActive, fmt.Sprintf(" Active %d ", pm.countByScope(ScopeActive))},
	}
	for _, sc := range scopes {
		pw := displayWidth(sc.label)
		if x+pw-1 > width {
			break
		}
		if pm.scope == sc.s {
			b.WriteString(wrapStyle(aBold+aPillBG+aPillFG, sc.label))
		} else {
			b.WriteString(wrapStyle(aMuted, sc.label))
		}
		pm.scopeHits = append(pm.scopeHits, hitScope{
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
		hint := "p:projects  Tab:scope  "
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

// renderTabs draws the clickable Tasks/Projects tabs starting at column x and
// returns the next free column.
func (m *ManagerModel) renderTabs(b *strings.Builder, width, row, x int) int {
	tabs := []struct {
		tab   ManagerTab
		label string
	}{
		{TabTasks, " Tasks "},
		{TabProjects, " Projects "},
	}
	for _, tb := range tabs {
		tw := displayWidth(tb.label)
		if x+tw-1 > width {
			break
		}
		if m.tab == tb.tab {
			b.WriteString(wrapStyle(aBold+aPillBG+aPillFG, tb.label))
		} else {
			b.WriteString(wrapStyle(aBtnBG+aSelFG, tb.label))
		}
		m.tabHits = append(m.tabHits, hitTab{
			box: rect{x1: x, y1: row, x2: x + tw - 1, y2: row},
			tab: tb.tab,
		})
		x += tw
		if x <= width {
			b.WriteByte(' ')
			x++
		}
	}
	return x
}

func (m *ManagerModel) renderTasks(width, height int) string {
	m.tabHits = nil
	m.projectRowHits = nil
	m.projectButtonHits = nil

	pm := m.PickerModel
	pm.scopeHits = nil
	pm.rowHits = nil
	pm.buttonHits = nil
	pm.searchHit = rect{}

	var lines []string
	lines = append(lines, m.renderTasksHeader(width, 1))
	lines = append(lines, pm.renderSearch(width, 2))

	bodyHeight := height - 4
	if bodyHeight < 6 {
		bodyHeight = 6
	}
	bodyStartRow := 3

	vis := pm.visibleTasks()
	splitMode := width >= 76

	if splitMode {
		leftW := width * 52 / 100
		if leftW < 38 {
			leftW = 38
		}
		rightW := width - leftW - 1
		if rightW < 28 {
			splitMode = false
		} else {
			pm.listRows = bodyHeight - 2
			if pm.listRows < 1 {
				pm.listRows = 1
			}
			pm.clampSelection(len(vis))
			leftLines := pm.renderListPanel(vis, leftW, bodyHeight, 1, bodyStartRow)
			rightLines := pm.renderPreviewPanel(pm.selectedTask(), rightW, bodyHeight)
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
		pm.listRows = listH - 2
		if pm.listRows < 1 {
			pm.listRows = 1
		}
		pm.clampSelection(len(vis))
		listLines := pm.renderListPanel(vis, width, listH, 1, bodyStartRow)
		lines = append(lines, listLines...)
		prevH := bodyHeight - listH
		if prevH >= 3 {
			lines = append(lines, pm.renderPreviewPanel(pm.selectedTask(), width, prevH)...)
		}
	}

	lines = append(lines, pm.renderPromptOrStatus(width))
	footerRow := len(lines) + 1
	lines = append(lines, pm.renderFooter(width, footerRow))

	return finalizeFrame(lines, width, height)
}

func (m *ManagerModel) renderProjectsHeader(width, row int) string {
	titlePlain := " ◆ REX-ADE "
	var b strings.Builder
	b.WriteString(wrapStyle(aBold+aCyan, titlePlain))
	x := displayWidth(titlePlain) + 1
	x = m.renderTabs(&b, width, row, x)

	used := x - 1
	if used < width {
		hint := "t:tasks  "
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

func (m *ManagerModel) renderProjects(width, height int) string {
	m.tabHits = nil
	m.projectRowHits = nil
	m.projectButtonHits = nil
	// Clear Tasks-tab hit regions so stale coordinates never leak across tabs.
	pm := m.PickerModel
	pm.scopeHits = nil
	pm.rowHits = nil
	pm.buttonHits = nil
	pm.searchHit = rect{}

	var lines []string
	lines = append(lines, m.renderProjectsHeader(width, 1))
	lines = append(lines, m.renderProjectsInfo(width, 2))

	bodyHeight := height - 4
	if bodyHeight < 6 {
		bodyHeight = 6
	}
	bodyStartRow := 3

	splitMode := width >= 76
	if splitMode {
		leftW := width * 52 / 100
		if leftW < 38 {
			leftW = 38
		}
		rightW := width - leftW - 1
		if rightW < 28 {
			splitMode = false
		} else {
			m.projectListRows = bodyHeight - 2
			if m.projectListRows < 1 {
				m.projectListRows = 1
			}
			m.clampProjectSelection()
			leftLines := m.renderProjectListPanel(leftW, bodyHeight, 1, bodyStartRow)
			rightLines := m.renderProjectPreviewPanel(rightW, bodyHeight)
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
		m.projectListRows = listH - 2
		if m.projectListRows < 1 {
			m.projectListRows = 1
		}
		m.clampProjectSelection()
		lines = append(lines, m.renderProjectListPanel(width, listH, 1, bodyStartRow)...)
		prevH := bodyHeight - listH
		if prevH >= 3 {
			lines = append(lines, m.renderProjectPreviewPanel(width, prevH)...)
		}
	}

	lines = append(lines, m.renderProjectsPromptOrStatus(width))
	footerRow := len(lines) + 1
	lines = append(lines, m.renderProjectsFooter(width, footerRow))

	return finalizeFrame(lines, width, height)
}

func (m *ManagerModel) renderProjectsInfo(width, row int) string {
	prefix := " ▣ "
	body := fmt.Sprintf("%d projects · Enter/double-click opens · f forgets", len(m.projects))
	if m.projMode == projModeConfirmForget {
		if rec := m.selectedProjectRec(); rec != nil {
			body = fmt.Sprintf("Confirm forget for %s", projectFriendlyName(*rec))
		}
	}
	inner := width - displayWidth(prefix)
	if inner < 0 {
		inner = 0
	}
	shown := padRightWidth(truncateWidth(body, inner), inner)
	return wrapStyle(aSearchBG+aCyan+aBold, prefix) + wrapStyle(aSearchBG+aSelFG, shown)
}

func projectFriendlyName(rec config.ProjectRecord) string {
	name := filepath.Base(rec.Root)
	if name == "" || name == "." || name == string(filepath.Separator) {
		name = rec.Key
	}
	if name == "" {
		name = "project"
	}
	return name
}

// projectTaskCounts counts tasks belonging to rec by matching Project key or Root.
func (m *ManagerModel) projectTaskCounts(rec config.ProjectRecord) (active, closed int) {
	for _, t := range m.PickerModel.tasks {
		if t == nil {
			continue
		}
		match := rec.Key != "" && t.Project == rec.Key
		if !match && rec.Root != "" && t.Root == rec.Root {
			match = true
		}
		if !match {
			continue
		}
		switch t.Status {
		case state.TaskStatusActive:
			active++
		case state.TaskStatusClosed:
			closed++
		}
	}
	return active, closed
}

func (m *ManagerModel) projectTeamState(rec config.ProjectRecord) string {
	if rec.Key == "" {
		return "blank"
	}
	resolved, err := team.Resolve(team.ResolveOptions{
		Paths:      m.paths,
		ProjectKey: rec.Key,
	})
	if err == nil && resolved.Exists {
		return string(resolved.Scope)
	}
	return "blank"
}

func (m *ManagerModel) renderProjectListPanel(width, height, startX, startY int) []string {
	innerW := width - 2
	if innerW < 10 {
		innerW = 10
	}
	rows := height - 2
	if rows < 1 {
		rows = 1
	}
	m.projectListRows = rows
	m.clampProjectSelection()

	title := fmt.Sprintf(" Projects (%d) ", len(m.projects))
	if len(m.projects) > rows {
		title = fmt.Sprintf(" Projects (%d-%d/%d) ", m.projectScroll+1, minInt(m.projectScroll+rows, len(m.projects)), len(m.projects))
	}
	topDashes := innerW - 1 - displayWidth(title)
	var out []string
	if topDashes >= 0 {
		out = append(out, wrapStyle(aBorder, "╭─")+wrapStyle(aBold+aCyan, title)+wrapStyle(aBorder, strings.Repeat("─", topDashes)+"╮"))
	} else {
		out = append(out, wrapStyle(aBorder, "╭"+strings.Repeat("─", innerW)+"╮"))
	}

	for i := 0; i < rows; i++ {
		idx := m.projectScroll + i
		screenY := startY + 1 + i
		if idx >= len(m.projects) {
			if len(m.projects) == 0 && i == rows/2-1 {
				empty := "No registered projects"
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
		rec := m.projects[idx]
		selected := idx == m.selectedProject
		rowText := m.formatProjectRow(rec, innerW, selected)
		out = append(out, wrapStyle(aBorder, "│")+rowText+wrapStyle(aBorder, "│"))
		m.projectRowHits = append(m.projectRowHits, hitProjectRow{
			box:   rect{x1: startX + 1, y1: screenY, x2: startX + width - 2, y2: screenY},
			key:   rec.Key,
			root:  rec.Root,
			index: idx,
		})
	}

	out = append(out, wrapStyle(aBorder, "╰"+strings.Repeat("─", innerW)+"╯"))
	return out
}

func (m *ManagerModel) formatProjectRow(rec config.ProjectRecord, innerW int, selected bool) string {
	cursor := "  "
	if selected {
		cursor = "▸ "
	}
	glyph := "◆"
	glyphStyle := aCyan
	if rec.Root != "" && rec.Root == m.PickerModel.projectRoot {
		glyphStyle = aGreen
	}
	active, closed := m.projectTaskCounts(rec)
	repos := len(rec.Repos)
	repoWord := "repos"
	if repos == 1 {
		repoWord = "repo"
	}
	var meta string
	if innerW >= 44 {
		meta = fmt.Sprintf("%d %s · %d active / %d closed", repos, repoWord, active, closed)
	} else {
		meta = fmt.Sprintf("%d %s · %dA/%dC", repos, repoWord, active, closed)
	}
	label := projectFriendlyName(rec)
	badge := ""
	if rec.Root != "" && rec.Root == m.PickerModel.projectRoot {
		badge = " ★"
	}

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
	styled := cursor + wrapStyle(glyphStyle, glyph) + " " + fullLabel + strings.Repeat(" ", pad) + wrapStyle(aMuted, meta) + " "
	if displayWidth(stripANSI(styled)) > innerW {
		return padRightWidth(truncateWidth(plain, innerW), innerW)
	}
	return styled + strings.Repeat(" ", innerW-displayWidth(stripANSI(styled)))
}

func (m *ManagerModel) renderProjectPreviewPanel(width, height int) []string {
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
	rec := m.selectedProjectRec()
	if rec == nil {
		content = append(content, wrapStyle(aMuted, "No projects yet — register one from a repo"))
	} else {
		active, closed := m.projectTaskCounts(*rec)
		content = append(content, wrapStyle(aBold, truncateWidth(" "+projectFriendlyName(*rec), innerW)))
		content = append(content, " "+wrapStyle(aCyan, "◆ PROJECT")+wrapStyle(aMuted, truncateWidth("  team "+m.projectTeamState(*rec), innerW-12)))

		if rows >= 6 {
			content = append(content, "")
			content = append(content, wrapStyle(aMuted, " Key      ")+truncateWidth(rec.Key, innerW-10))
			content = append(content, wrapStyle(aMuted, " Root     ")+truncateWidth(rec.Root, innerW-10))
			repos := "-"
			if len(rec.Repos) > 0 {
				repos = strings.Join(rec.Repos, ", ")
			}
			content = append(content, wrapStyle(aMuted, " Repos    ")+truncateWidth(fmt.Sprintf("%d · %s", len(rec.Repos), repos), innerW-10))
			content = append(content, wrapStyle(aMuted, " Team     ")+truncateWidth("team "+m.projectTeamState(*rec), innerW-10))
			if rec.SessionLabel != "" {
				content = append(content, wrapStyle(aMuted, " Session  ")+truncateWidth(rec.SessionLabel, innerW-10))
			}
			content = append(content, wrapStyle(aMuted, " Tasks    ")+truncateWidth(fmt.Sprintf("%d active · %d closed", active, closed), innerW-10))
		} else {
			content = append(content, wrapStyle(aMuted, " ")+truncateWidth(rec.Root, innerW-1))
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

func (m *ManagerModel) renderProjectsPromptOrStatus(width int) string {
	if m.projMode == projModeConfirmForget {
		name := ""
		if rec := m.selectedProjectRec(); rec != nil {
			name = projectFriendlyName(*rec)
		}
		msg := fmt.Sprintf(" Forget project %q? Press y to confirm, Esc to cancel", name)
		return wrapStyle(aBold+aRed, truncateWidth(msg, width))
	}
	if msg, isErr := m.activeStatus(); msg != "" {
		style := aGreen
		if isErr {
			style = aRed
		}
		return wrapStyle(style, truncateWidth(" "+msg, width))
	}
	return wrapStyle(aDim+aMuted, truncateWidth(" ↑↓/jk or click select · Enter/O or double-click opens · f forget · t tasks", width))
}

func (m *ManagerModel) renderProjectsFooter(width, row int) string {
	buttons := []struct {
		action string
		label  string
		style  string
	}{
		{"open", " ↵ Open ", aBold + aPillBG + aPillFG},
		{"forget", " f Forget ", aBtnBG + aSelFG},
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
		m.projectButtonHits = append(m.projectButtonHits, hitButton{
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
