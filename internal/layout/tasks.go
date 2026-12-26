package layout

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/smarticen/rex-ade/internal/state"
)

// RenameTask sets a new display name on a task.
func (s *Scheduler) RenameTask(query, newName string) (*state.Task, error) {
	newName = strings.TrimSpace(newName)
	if strings.IndexFunc(newName, unicode.IsControl) >= 0 {
		return nil, fmt.Errorf("invalid task name")
	}
	if newName == "" {
		return nil, fmt.Errorf("new task name cannot be empty")
	}
	registry, err := state.Open(s.Paths.StateDir)
	if err != nil {
		return nil, err
	}
	defer registry.Close()
	t, err := registry.FindTask(query)
	if err != nil {
		return nil, err
	}
	t.Name = newName
	t.UpdatedAt = time.Now().UTC()
	if err := registry.Save(); err != nil {
		return nil, err
	}
	return t.Clone(), nil
}

// ArchiveTask marks a non-active task as archived (hiding it from default resume pickers).
func (s *Scheduler) ArchiveTask(query string) (*state.Task, error) {
	selected, err := s.refreshSelection(query)
	if err != nil {
		return nil, err
	}
	registry, err := state.Open(s.Paths.StateDir)
	if err != nil {
		return nil, err
	}
	defer registry.Close()
	t, err := registry.FindTask(state.ExactTask(selected.ID))
	if err != nil {
		return nil, err
	}
	if t.Status == state.TaskStatusActive {
		return nil, fmt.Errorf("task %q is still active; close its tab first", t.DisplayName())
	}
	t.Status = state.TaskStatusArchived
	t.UpdatedAt = time.Now().UTC()
	if err := registry.Save(); err != nil {
		return nil, err
	}
	return t.Clone(), nil
}

// DeleteTask removes a task record from registry.json (refusing active tasks unless force is true).
func (s *Scheduler) DeleteTask(query string, force bool) (*state.Task, error) {
	selected, err := s.refreshSelection(query)
	if err != nil {
		return nil, err
	}
	registry, err := state.Open(s.Paths.StateDir)
	if err != nil {
		return nil, err
	}
	defer registry.Close()
	t, err := registry.FindTask(state.ExactTask(selected.ID))
	if err != nil {
		return nil, err
	}
	if t.Status == state.TaskStatusActive && !force {
		return nil, fmt.Errorf("task %q is still active; close its tab first or pass --force", t.DisplayName())
	}
	cp := t.Clone()
	registry.ReleaseTask(t)
	delete(registry.Tasks, t.ID)
	if err := registry.Save(); err != nil {
		return nil, err
	}
	return cp, nil
}
