package tui

import (
	"os"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/state"
)

// The inline picker uses the same model, event loop and rendering as the
// floating manager, with only task-derived project headings.
type PickerModel struct{ *ManagerModel }

type PickerAction int

const (
	ActionCancel PickerAction = iota
	ActionResume
	ActionResumeFresh
)

type PickerOptions struct {
	Tasks        []*state.Task
	Paths        config.Paths
	ProjectRoot  string
	InitialScope Scope
	Restore      RestoreOptions
	OnRename     func(taskID, newName string) (*state.Task, error)
	OnArchive    func(taskID string) (*state.Task, error)
	OnDelete     func(taskID string) error
	In           *os.File
	Out          *os.File
}

// RestoreOptions describes the requested layout in the inline picker and
// the noninteractive list of candidates. A live tab is always focused as is.
type RestoreOptions struct {
	Fresh, AllPanes, NoBoard, KeepShell bool
}

func (o RestoreOptions) Panes(t *state.Task) []state.TaskPane {
	if t.Status == state.TaskStatusActive {
		var live []state.TaskPane
		for _, pane := range t.Panes {
			if !pane.Closed {
				live = append(live, pane)
			}
		}
		return live
	}
	panes := t.ResumablePanes(o.AllPanes)
	if o.Fresh {
		for i := range panes {
			panes[i].AgentSessionID = ""
		}
	}
	return panes
}

type PickerResult struct {
	Action     PickerAction
	TaskID     string
	TaskStatus string
}

func NewPickerModel(opts PickerOptions) *PickerModel {
	m := NewManagerModel(ManagerOptions{
		Tasks: opts.Tasks, Paths: opts.Paths, ProjectRoot: opts.ProjectRoot,
		InitialScope: opts.InitialScope, OnRename: opts.OnRename,
		OnArchive: opts.OnArchive, OnDelete: opts.OnDelete,
	})
	m.restore = opts.Restore
	return &PickerModel{m}
}

func pickerResult(res ManagerResult) PickerResult {
	switch res.Action {
	case ManagerResume:
		return PickerResult{Action: ActionResume, TaskID: res.TaskID, TaskStatus: res.TaskStatus}
	case ManagerResumeFresh:
		return PickerResult{Action: ActionResumeFresh, TaskID: res.TaskID, TaskStatus: res.TaskStatus}
	default:
		return PickerResult{}
	}
}

func (m *PickerModel) HandleEvent(ev Event) (PickerResult, bool) {
	res, done := m.ManagerModel.HandleEvent(ev)
	return pickerResult(res), done
}

func RunTaskPicker(opts PickerOptions) (PickerResult, error) {
	res, err := NewPickerModel(opts).run(opts.In, opts.Out)
	return pickerResult(res), err
}
