package tui

import (
	"strings"

	"github.com/smarticen/rex-ade/internal/display"
	"github.com/smarticen/rex-ade/internal/state"
)

// Call the store before changing the displayed snapshot. A failed operation
// leaves the source rows and selection intact.
func (m *ManagerModel) change(action string) {
	key := m.selection()
	if action == "confirm" && m.mode == modeConfirmForget {
		rec := m.selectedProjectRec()
		if rec == nil || !m.current().group.Registered || rec.Key != m.targetID {
			return
		}
		if m.opts.OnForget != nil {
			if err := m.opts.OnForget(rec.Key); err != nil {
				m.setStatus("Forget failed: "+err.Error(), true)
				return
			}
		}
		m.setStatus("Forgot "+m.projectLabel(rec.Root, rec.Key, 48), false)
		for i := range m.projects {
			if identify(&m.projects[i]) == key.project {
				m.projects = append(m.projects[:i], m.projects[i+1:]...)
				break
			}
		}
	} else {
		t := m.selectedTask()
		if t == nil || action != "archive" && t.ID != m.targetID {
			return
		}
		if !m.changeTask(t, action) {
			return
		}
	}
	m.revision++
	m.rebuild(key)
	if selected := m.selectedTask(); action != "save" || selected == nil || selected.ID != m.targetID {
		m.details = false
	}
}

func (m *ManagerModel) changeTask(t *state.Task, action string) bool {
	var updated *state.Task
	var err error
	switch action {
	case "confirm":
		if t.Status == state.TaskStatusActive {
			return false
		}
		if m.opts.OnDelete != nil {
			if err := m.opts.OnDelete(t.ID); err != nil {
				m.setStatus("Delete failed: "+err.Error(), true)
				return false
			}
		}
		for i, item := range m.tasks {
			if item == t {
				m.tasks = append(m.tasks[:i], m.tasks[i+1:]...)
				break
			}
		}
		m.setStatus("Deleted "+display.TaskTitle(t), false)
	case "archive":
		if m.opts.OnArchive != nil {
			updated, err = m.opts.OnArchive(t.ID)
			if err != nil {
				m.setStatus("Archive failed: "+err.Error(), true)
				return false
			}
		}
		t.Status = state.TaskStatusArchived
		m.setStatus("Archived "+display.TaskTitle(t), false)
	case "save":
		name := strings.TrimSpace(m.editor.value())
		if m.opts.OnRename != nil {
			updated, err = m.opts.OnRename(t.ID, name)
			if err != nil {
				m.setStatus("Rename failed: "+err.Error(), true)
				return false
			}
		}
		t.Name = name
		m.setStatus("Renamed to "+name, false)
	}
	if updated != nil && updated.ID == t.ID {
		*t = *updated.Clone()
	}
	return true
}
