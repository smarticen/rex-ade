package tui

import (
	"strings"

	"github.com/smarticen/rex-ade/internal/state"
)

// A key refers to a registry identity, never an index, display name or
// shortened ID. Project and task rows share one ordered keyboard path.
type treeKey struct {
	taskID  string
	project projectID
	heading bool
}

type treeRow struct {
	group *projectInfo
	task  *state.Task // nil on the parent
}

func (r treeRow) key() treeKey {
	if r.task != nil {
		return treeKey{taskID: r.task.ID}
	}
	return treeKey{project: r.group.id, heading: true}
}

func (m *ManagerModel) folds() map[projectID]bool {
	if m.query != "" {
		return m.searchFolded
	}
	return m.folded
}

func (g *projectInfo) matches(q string) bool {
	p := &g.Project
	return q == "" || matches(q, p.Root, p.Key, p.SessionLabel) || matches(q, p.Repos...)
}

// Filtering and folding are separate. Search temporarily reveals matches.
// Clearing it restores the original set of collapsed projects. Totals include
// folded children, and a project preview contains only admitted children.
func (m *ManagerModel) filter(keep treeKey) {
	m.scopeCounts = [scopeCount]int{}
	m.nodes = nil
	m.branches = 0
	m.showState = false
	q := strings.ToLower(strings.TrimSpace(m.query))
	for _, g := range m.groups {
		g.header = -1
		g.matched = g.matched[:0]
		rec := &g.Project
		byProject := g.matches(q)
		for _, t := range g.Tasks {
			if !byProject && !taskMatchesQuery(t, q) && !matches(q, m.titles[t], m.tags[t]) {
				continue
			}
			include := [scopeCount]bool{
				ScopeAll:    true,
				ScopeClosed: t.Status == state.TaskStatusClosed,
				ScopeHere:   m.projectRoot != "" && rec.Root == m.projectRoot && t.Status != state.TaskStatusArchived,
				ScopeActive: t.Status == state.TaskStatusActive,
			}
			for i, ok := range include {
				if ok {
					m.scopeCounts[i]++
				}
			}
			if include[m.scope] {
				g.matched = append(g.matched, t)
				m.showState = m.showState || t.Status != state.TaskStatusClosed
			}
		}
		if len(g.matched) == 0 && !(byProject && g.Registered && m.scope == ScopeAll) {
			continue
		}
		g.header = len(m.nodes)
		m.branches++
		m.nodes = append(m.nodes, treeRow{group: g})
		if m.folds()[g.id] {
			if keep.taskID != "" {
				for _, t := range g.matched {
					if keep.taskID == t.ID {
						keep = treeKey{project: g.id, heading: true}
						break
					}
				}
			}
			continue
		}
		for _, t := range g.matched {
			m.nodes = append(m.nodes, treeRow{group: g, task: t})
		}
	}
	m.hidden = treeKey{}
	if len(m.nodes) == 0 {
		m.hidden = keep
		m.selected, m.scroll = 0, 0
		return
	}
	first := -1
	for i, row := range m.nodes {
		if row.key() == keep || (keep.heading && row.task == nil && keep.project.root != "" && keep.project.root == row.group.Project.Root) {
			m.selected = i
			m.clamp()
			return
		}
		if row.task != nil && first < 0 {
			first = i
		}
	}
	m.selected = max(0, first)
	if keep.heading && m.query == "" {
		m.selected = 0
	}
	m.scroll = 0
	m.clamp()
}

// Legacy --tab and Rex navigation requests choose a row, never a new page.
func (m *ManagerModel) locate(target TreeFocus) {
	row := m.current()
	if row == nil {
		return
	}
	if target == FocusProject {
		m.selected = row.group.header
	} else if row.task == nil {
		if len(row.group.matched) > 0 {
			m.child()
		} else {
			for i, n := range m.nodes {
				if n.task != nil {
					m.selected = i
					break
				}
			}
		}
	}
	m.clamp()
}

func (m *ManagerModel) toggle(g *projectInfo) {
	if g == nil || len(g.matched) == 0 {
		return
	}
	m.details = false
	m.folds()[g.id] = !m.folds()[g.id]
	m.filter(treeKey{heading: true, project: g.id})
}

func (m *ManagerModel) allFolded() bool {
	return len(m.nodes) == m.branches
}

func (m *ManagerModel) toggleAll() {
	row := m.current()
	if row == nil {
		return
	}
	collapse := !m.allFolded()
	for _, g := range m.groups {
		if g.header >= 0 && len(g.matched) > 0 {
			m.folds()[g.id] = collapse
		}
	}
	m.details = false
	m.filter(treeKey{heading: true, project: row.group.id})
}

func (m *ManagerModel) parent() {
	if row := m.current(); row != nil {
		m.details = false
		m.selected = row.group.header
		m.clamp()
	}
}

func (m *ManagerModel) child() {
	row := m.current()
	if row == nil || row.task != nil || len(row.group.matched) == 0 {
		return
	}
	m.revealTask(row.group, row.group.matched[0].ID)
}

func (m *ManagerModel) revealTask(g *projectInfo, id string) {
	if m.folds()[g.id] {
		delete(m.folds(), g.id)
		m.filter(treeKey{taskID: id})
		return
	}
	for i := g.header + 1; i < len(m.nodes) && m.nodes[i].group == g; i++ {
		if m.nodes[i].task.ID == id {
			m.selected = i
			m.clamp()
			return
		}
	}
}

func (m *ManagerModel) nextProject() {
	row := m.current()
	if row == nil {
		return
	}
	if row.task != nil {
		m.parent()
		return
	}
	for i := m.selected + 1; i < len(m.nodes); i++ {
		if m.nodes[i].task == nil {
			m.selected = i
			m.clamp()
			return
		}
	}
	m.selected = 0
	m.clamp()
}

// reveal uses the exact identity chosen in Rex's palette. History under a
// forgotten project must not masquerade as a registered project.
func (m *ManagerModel) reveal(target string) bool {
	kind, id, _ := strings.Cut(target, ":")
	if id == "" {
		return false
	}
	for _, g := range m.groups {
		if g.header < 0 {
			continue
		}
		if kind == "project" && g.Registered && g.Project.Key == id {
			m.selected = g.header
			m.clamp()
			return true
		}
		if kind == "task" {
			for _, t := range g.matched {
				if t.ID == id {
					m.revealTask(g, id)
					return true
				}
			}
		}
	}
	return false
}
