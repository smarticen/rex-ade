package tui

import (
	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/display"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/terminal"
)

type projectID struct{ key, root string }

func identify(p *config.ProjectRecord) projectID {
	if p == nil {
		return projectID{}
	}
	return projectID{p.Key, p.Root}
}

type projectInfo struct {
	display.ProjectGroup
	id      projectID
	matched []*state.Task
	header  int
}

func (m *ManagerModel) indexSnapshot() {
	groups := display.GroupProjects(m.tasks, m.projects)
	display.PreferProject(groups, m.projectRoot)
	m.groups = make([]*projectInfo, 0, len(groups))
	m.panes = make(map[*state.Task][]state.TaskPane)
	m.titles = make(map[*state.Task]string, len(m.tasks))
	m.tags = make(map[*state.Task]string)
	for _, group := range groups {
		id := identify(&group.Project)
		m.groups = append(m.groups, &projectInfo{ProjectGroup: group, id: id})
		names := map[string][]*state.Task{}
		for _, t := range group.Tasks {
			title := display.TaskTitle(t)
			m.titles[t] = title
			// Time already separates otherwise identical automatic labels.
			// A short ID is necessary only if both match at minute precision.
			key := title
			if display.AutomaticName(t) {
				key += "\x00" + display.LabelTime(t).Local().Format("2006-01-02 15:04")
			}
			names[key] = append(names[key], t)
		}
		for _, tasks := range names {
			if len(tasks) < 2 {
				continue
			}
			ids := make([]string, len(tasks))
			for i, t := range tasks {
				ids[i] = t.ID
			}
			for i, hint := range display.IDHints(ids) {
				m.tags[tasks[i]] = hint
			}
		}
	}
	m.labels = display.ProjectLabels(groups)
}

// A narrow cell must not drop the only distinguishing parent. Fall back to
// the suffix of the stable project key, retaining the basename when possible.
func (m *ManagerModel) projectLabel(root, fallback string, width int) string {
	label, ok := m.labels[root]
	if !ok || label.Base == "" {
		return terminal.Truncate(terminal.Clean(fallback), width)
	}
	if label.Tag != "" && terminal.Width(label.Name) > width {
		space := width - terminal.Width(label.Tag) - 1
		if space < 2 {
			return terminal.Clip(label.Tag, width)
		}
		return terminal.Truncate(label.Base, space) + " " + label.Tag
	}
	return terminal.Truncate(label.Name, width)
}

// The toolbar and preview share the same pane restoration plan.
func (m *ManagerModel) taskPanes(t *state.Task) []state.TaskPane {
	if cached, ok := m.panes[t]; ok {
		return cached
	}
	panes := m.restore.Panes(t)
	m.panes[t] = panes
	return panes
}
