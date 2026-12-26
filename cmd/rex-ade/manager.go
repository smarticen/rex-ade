package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/layout"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/tui"
)

func managerSnapshot(parent context.Context, s *layout.Scheduler) ([]*state.Task, []config.ProjectRecord, bool, error) {
	ctx, cancel := context.WithTimeout(parent, 4*time.Second)
	defer cancel()
	probe := *s
	if c, ok := probe.Client.(*rex.CLIClient); ok {
		probe.Client = c.WithContext(ctx)
	}
	tasks, online, err := probe.RefreshTasks()
	if err != nil {
		return nil, nil, false, err
	}
	projects, err := probe.Paths.ListProjects()
	return tasks, projects, online, err
}

func runManagerTUI(s *layout.Scheduler, paths config.Paths, opts manageOptions) error {
	resolveManagerRoot(&opts)
	focus, scope := managerInitialSelection(opts)
	m := tui.ManagerOptions{
		Paths: paths, ProjectRoot: opts.Root, InitialFocus: focus, InitialScope: scope, Reveal: opts.Reveal,
		OnRename:  func(id, name string) (*state.Task, error) { return s.RenameTask(state.ExactTask(id), name) },
		OnArchive: func(id string) (*state.Task, error) { return s.ArchiveTask(state.ExactTask(id)) },
		OnDelete:  func(id string) error { _, err := s.DeleteTask(state.ExactTask(id), false); return err },
		OnForget:  paths.RemoveProject,
	}
	if path := navigationPath(opts.StateDir, os.Getenv("REX_BLOCK")); path != "" {
		defer os.Remove(path)
		m.OnNavigate = func() (tui.Navigation, bool) { return consumeNavigation(path) }
	}
	for {
		ctx, stop := context.WithCancel(context.Background())
		m.OnRefresh = func() ([]*state.Task, []config.ProjectRecord, bool, error) { return managerSnapshot(ctx, s) }
		tasks, projects, online, err := m.OnRefresh()
		if err != nil {
			stop()
			return err
		}
		m.Tasks, m.Projects, m.Offline = tasks, projects, !online
		result, err := tui.RunManager(m)
		stop()
		if err != nil {
			return err
		}
		if result.Action == tui.ManagerCancel {
			return nil
		}
		if err := applyManagerResult(s, result); err != nil {
			m.InitialStatus = err.Error()
			m.Reveal = ""
			if result.Action == tui.ManagerOpenProject || result.Action == tui.ManagerCreateTask {
				m.InitialFocus = tui.FocusProject
				m.Reveal = "project:" + result.ProjectKey
			} else {
				m.InitialFocus = tui.FocusTask
			}
			continue
		}
		return nil
	}
}

func applyManagerResult(s *layout.Scheduler, result tui.ManagerResult) error {
	switch result.Action {
	case tui.ManagerResume, tui.ManagerResumeFresh:
		if result.TaskStatus != state.TaskStatusActive {
			if err := ensureRuntimeAssets(s.Paths); err != nil {
				return err
			}
		}
		res, err := s.ResumeTask(layout.ResumeOptions{
			TaskQuery: state.ExactTask(result.TaskID), CurrentBlock: os.Getenv("REX_BLOCK"),
			NewTab: true, Fresh: result.Action == tui.ManagerResumeFresh, ExpectedStatus: result.TaskStatus,
		})
		if err != nil {
			return err
		}
		return sessionFocusError(res.SessionID, res.FocusErr)
	case tui.ManagerCreateTask:
		rec, err := registeredProject(s.Paths, result.ProjectKey, result.ProjectRoot)
		if err != nil {
			return err
		}
		return createProjectTask(s, rec, result.TaskName)
	case tui.ManagerOpenProject:
		return openRegistered(s, result.ProjectKey, result.ProjectRoot)
	}
	return fmt.Errorf("unknown manager action")
}

// Both the native prompt and Task Explorer start the same lead-only task.
// A failure focusing a newly created tab must never cause an automatic retry.
func createProjectTask(s *layout.Scheduler, rec config.ProjectRecord, name string) error {
	if err := ensureRuntimeAssets(s.Paths); err != nil {
		return err
	}
	result, err := s.CreateTask(rec, "", name, false)
	if err != nil {
		return err
	}
	return sessionFocusError(result.Window.SessionID, result.FocusErr)
}
