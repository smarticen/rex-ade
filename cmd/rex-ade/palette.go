package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/smarticen/rex-ade/internal/layout"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
)

func runPalette(s *layout.Scheduler, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("_palette", flag.ContinueOnError)
	block := fs.String("block", "", "source block")
	session := fs.String("session", "", "source session")
	view := fs.String("view", "switch", "native prompt")
	menu := fs.String("menu", "", "project or task actions")
	selected := fs.String("select", "", "selected item")
	name := fs.String("name", "", "new task name")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *block == "" || fs.NArg() != 0 {
		return fmt.Errorf("expected a source block")
	}
	src, err := resolveOrigin(s.Client, s.Paths, *block, *session, "", "")
	if err != nil {
		return err
	}
	emit := func(v palette, err error) error {
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(v)
	}
	if *menu != "" && *view != "workspace" {
		return fmt.Errorf("unexpected target for %q", *view)
	}
	switch *view {
	case "workspace":
		if *selected != "" {
			return applyWorkspaceAction(s, src, *menu, *selected, *name)
		}
		if *menu != "" {
			return emit(workspaceActions(s, src, *menu))
		}
	case "status":
		if *selected == "" {
			return emit(statusPalette(s, src))
		}
		if !strings.HasPrefix(*selected, "pane:") {
			return fmt.Errorf("expected a team member")
		}
	case "resume":
		if *selected != "" && !strings.HasPrefix(*selected, "resume:") {
			return fmt.Errorf("expected a closed task")
		}
	case "switch":
		if strings.HasPrefix(*selected, "fresh:") {
			return fmt.Errorf("unexpected selection")
		}
	default:
		return fmt.Errorf("unknown native view %q", *view)
	}
	if *selected != "" {
		return applySelection(s, src, *selected, *name)
	}
	tasks, _, err := s.RefreshTasks()
	if err != nil {
		return err
	}
	projects, err := s.Paths.ListProjects()
	if err != nil {
		return err
	}
	return emit(projectPalette(*view, src, tasks, projects), nil)
}

func applySelection(s *layout.Scheduler, src origin, selected, name string) error {
	action, id, _ := strings.Cut(selected, ":")
	if id == "" {
		return fmt.Errorf("invalid selection")
	}
	switch action {
	case "pane":
		if src.Task == nil {
			break
		}
		for _, p := range src.Task.Panes {
			if p.Closed || p.BlockID != id {
				continue
			}
			live, err := rex.Inspect(s.Client, id)
			if err != nil {
				return err
			}
			if live.SessionID != src.SessionID || live.WindowID != src.WindowID || live.ID != id || live.Label != p.Alias {
				break
			}
			return s.Client.FocusBlock(src.SessionID, id)
		}
	case "rename":
		if src.Task == nil || src.Task.ID != id {
			break
		}
		_, err := s.RenameTask(state.ExactTask(id), name)
		return err
	case "focus", "resume", "fresh":
		expected := state.TaskStatusActive
		if action != "focus" {
			expected = state.TaskStatusClosed
			if err := ensureRuntimeAssets(s.Paths); err != nil {
				return err
			}
		}
		result, err := s.ResumeTask(layout.ResumeOptions{TaskQuery: state.ExactTask(id), ExpectedStatus: expected, NewTab: true, Fresh: action == "fresh"})
		if err != nil {
			return err
		}
		return sessionFocusError(result.SessionID, result.FocusErr)
	case "project":
		return openRegistered(s, id, "")
	}
	return fmt.Errorf("selection no longer available")
}

func openRegistered(s *layout.Scheduler, key, expectedRoot string) error {
	p, err := registeredProject(s.Paths, key, expectedRoot)
	if err != nil {
		return err
	}
	res, err := s.OpenProject(p.Root)
	if err != nil {
		return err
	}
	return sessionFocusError(res.Session.ID, res.FocusErr)
}

func sessionFocusError(id string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("could not focus session %q: %w", id, err)
}
