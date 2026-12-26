package tui

import (
	"os"
	"slices"
	"strings"
	"time"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/display"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/terminal"
)

// TreeFocus chooses a parent or child row on entry or external navigation.
type TreeFocus int

const (
	FocusTask TreeFocus = iota
	FocusProject
	KeepFocus // update the current directory while preserving the selected row
)

// Scope is also the order of the four task filters and their number keys.
type Scope int

const (
	ScopeClosed Scope = iota
	ScopeHere
	ScopeAll
	ScopeActive
	scopeCount
)

type Navigation struct {
	Focus        TreeFocus
	Scope        Scope
	Root, Reveal string
}

type ManagerOptions struct {
	Reveal        string
	Tasks         []*state.Task
	Projects      []config.ProjectRecord
	Paths         config.Paths
	ProjectRoot   string
	InitialFocus  TreeFocus
	InitialScope  Scope
	InitialStatus string
	Offline       bool
	OnRename      func(taskID, newName string) (*state.Task, error)
	OnArchive     func(taskID string) (*state.Task, error)
	OnDelete      func(taskID string) error
	OnForget      func(projectKey string) error
	// OnRefresh runs in the background and returns whether Rex was reachable.
	OnRefresh func() ([]*state.Task, []config.ProjectRecord, bool, error)
	// OnNavigate consumes a pending request to refocus an existing Rex layer.
	OnNavigate func() (Navigation, bool)
	In         *os.File
	Out        *os.File
}

type ManagerAction int

const (
	ManagerCancel ManagerAction = iota
	ManagerResume
	ManagerResumeFresh
	ManagerOpenProject
	ManagerCreateTask
)

type ManagerResult struct {
	Action      ManagerAction
	TaskID      string
	TaskStatus  string
	TaskName    string
	ProjectKey  string
	ProjectRoot string
}

type inputMode int

const (
	modeNormal inputMode = iota
	modeSearch
	modeRename
	modeNewTask
	modeConfirmDelete
	modeConfirmForget
	modeActions
	modeScope
)

// One cursor, search and viewport cover the whole project tree.
type ManagerModel struct {
	opts        ManagerOptions
	restore     RestoreOptions
	projectRoot string
	tasks       []*state.Task
	projects    []config.ProjectRecord
	groups      []*projectInfo
	labels      map[string]display.ProjectLabel
	panes       map[*state.Task][]state.TaskPane
	tags        map[*state.Task]string
	titles      map[*state.Task]string

	scope                      Scope
	scopeCounts                [scopeCount]int
	query                      string
	nodes                      []treeRow
	branches                   int
	showState                  bool
	selected, scroll, listRows int
	folded, searchFolded       map[projectID]bool
	hidden                     treeKey

	details                               bool
	detailScroll, detailRows, detailLimit int
	focusPane                             int
	focusAlias                            string

	mode             inputMode
	menuIndex        int
	trigger          rect // Mouse target that opened a destructive confirmation.
	editor           textEditor
	targetID         string
	lastClickID      treeKey
	lastClickTime    time.Time
	nowFn            func() time.Time
	statusMsg        string
	statusErr        bool
	statusUntil      time.Time
	offline          bool
	refreshing       bool
	refreshRequested bool
	pendingReveal    string
	revision         uint64
	hitMap
}

func NewManagerModel(opts ManagerOptions) *ManagerModel {
	m := &ManagerModel{projectRoot: opts.ProjectRoot, offline: opts.Offline, nowFn: time.Now, folded: map[projectID]bool{}}
	m.scope = validScope(opts.InitialScope)
	m.snapshot(opts.Tasks, opts.Projects)
	if opts.Reveal != "" {
		if !m.reveal(opts.Reveal) {
			m.setStatus("Selection no longer available", true)
		}
	} else {
		m.locate(opts.InitialFocus)
	}
	opts.Tasks, opts.Projects = nil, nil
	m.opts = opts
	if opts.InitialStatus != "" {
		m.setStatus(opts.InitialStatus, true)
	}
	return m
}

func validScope(scope Scope) Scope {
	if scope < 0 || scope >= scopeCount {
		return ScopeClosed
	}
	return scope
}

func (m *ManagerModel) snapshot(tasks []*state.Task, projects []config.ProjectRecord) {
	key := m.selection()
	m.tasks = make([]*state.Task, 0, len(tasks))
	for _, t := range tasks {
		if t != nil {
			m.tasks = append(m.tasks, t.Clone())
		}
	}
	m.projects = slices.Clone(projects)
	for i := range m.projects {
		m.projects[i].Repos = slices.Clone(m.projects[i].Repos)
	}
	m.rebuild(key)
}

func (m *ManagerModel) rebuild(key treeKey) {
	m.hitMap = hitMap{}
	m.lastClickID = treeKey{}
	m.indexSnapshot()
	m.filter(key)
	if t := m.selectedTask(); t == nil || key.taskID != t.ID {
		m.details = false
	}
}

func (m *ManagerModel) selectedTask() *state.Task {
	if row := m.current(); row != nil {
		return row.task
	}
	return nil
}

func (m *ManagerModel) selectedProjectRec() *config.ProjectRecord {
	if row := m.current(); row != nil && row.task == nil {
		return &row.group.Project
	}
	return nil
}

func (m *ManagerModel) current() *treeRow {
	if m.selected < 0 || m.selected >= len(m.nodes) {
		return nil
	}
	return &m.nodes[m.selected]
}

func (m *ManagerModel) selection() treeKey {
	if row := m.current(); row != nil {
		return row.key()
	}
	return m.hidden
}

func matches(q string, fields ...string) bool {
	for _, field := range fields {
		if strings.Contains(strings.ToLower(field), q) {
			return true
		}
	}
	return false
}

func taskMatchesQuery(t *state.Task, q string) bool {
	if q == "" || matches(q, t.ID, t.Name, t.Root, t.Project, t.Status) {
		return true
	}
	for _, p := range t.Panes {
		if matches(q, p.Alias, p.Member, p.Harness, p.Model, p.Repo) {
			return true
		}
	}
	return false
}

// Keep the selection and the viewport valid even if items disappear or the
// terminal grows while the list is scrolled to its last item.
func clampList(index, offset *int, total, rows int) {
	if rows < 1 {
		rows = 1
	}
	if *index >= total {
		*index = total - 1
	}
	if *index < 0 {
		*index = 0
	}
	if *offset > total-rows {
		*offset = total - rows
	}
	if *offset < 0 {
		*offset = 0
	}
	if *index < *offset {
		*offset = *index
	} else if *index >= *offset+rows {
		*offset = *index - rows + 1
	}
}

func (m *ManagerModel) clamp() {
	clampList(&m.selected, &m.scroll, len(m.nodes), m.listRows)
}

func (m *ManagerModel) setScope(scope Scope) {
	m.details = false
	m.scope = validScope(scope)
	m.filter(m.selection())
}

func (m *ManagerModel) setQuery(q string) {
	key := m.selection()
	m.query = q
	m.searchFolded = map[projectID]bool{}
	m.filter(key)
	// A heading retained just to give its matching children context must
	// not become the default action for a task-only search.
	if row := m.current(); row != nil && row.task == nil && !row.group.matches(strings.ToLower(strings.TrimSpace(q))) {
		m.child()
	}
}

func (m *ManagerModel) setStatus(msg string, failed bool) {
	m.statusMsg, m.statusErr = terminal.Clean(msg), failed
	m.statusUntil = m.nowFn().Add(4 * time.Second)
}

func (m *ManagerModel) expireStatus() bool {
	if m.statusMsg == "" || m.nowFn().Before(m.statusUntil) {
		return false
	}
	m.statusMsg = ""
	return true
}
