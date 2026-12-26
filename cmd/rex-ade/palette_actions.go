package main

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/display"
	"github.com/smarticen/rex-ade/internal/layout"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/terminal"
)

// Build a second, contextual prompt only for the row the user chose. No
// commands, chat text, token or environment are part of the prompt.
func workspaceActions(s *layout.Scheduler, src origin, target string) (palette, error) {
	kind, id, _ := strings.Cut(target, ":")
	var v palette
	if id == "" {
		return v, fmt.Errorf("missing workspace selection")
	}
	switch kind {
	case "project", "here":
		project, err := workspaceProject(s.Paths, src, target)
		if err != nil {
			return v, err
		}
		// Rex places the title and editable text on the same line.
		name := display.ProjectName(project.Root, project.Key)
		v.Title = terminal.Truncate(name, 16)
		v.Items = []paletteItem{
			{ID: target, Title: display.OpenProject, Icon: "folder"},
			{ID: "new:" + id, Title: display.NewTask, Icon: "plus"},
		}
		if v.Title != name {
			v.Items[0].Subtitle = name
		}
		if kind == "here" {
			// The Explorer only lists saved projects.
			return v.bounded(), nil
		}
	case "task":
		reg, err := state.Snapshot(s.Paths.StateDir)
		if err != nil {
			return v, err
		}
		t, err := reg.FindTask(state.ExactTask(id))
		if err != nil {
			return v, err
		}
		if t.Status != state.TaskStatusActive && t.Status != state.TaskStatusClosed {
			return v, fmt.Errorf("selection no longer available")
		}
		v.Automatic = display.AutomaticName(t)
		v.Current = display.TaskTitle(t)
		v.Title = terminal.Truncate(v.Current, 22)
		detail := display.ProjectName(t.Root, t.Project)
		if v.Title != v.Current {
			detail = paletteContext(detail, v.Current)
		}
		switch {
		case t.Status == state.TaskStatusActive && src.Task != nil && src.Task.ID == id:
			for _, p := range t.ResumablePanes(false) {
				if !p.Closed && p.BlockID != "" && strings.TrimSpace(terminal.Clean(p.Alias)) != "" {
					v.Items = append(v.Items, memberChoice(p))
				}
			}
		case t.Status == state.TaskStatusActive && t.SessionID != "" && t.WindowID != "":
			v.Items = append(v.Items, paletteItem{ID: "focus:" + id, Title: display.FocusTab, Icon: "terminal"})
		case t.Status == state.TaskStatusClosed && t.HasLead():
			v.Items = append(v.Items, paletteItem{ID: "resume:" + id, Title: display.ResumeTask, Icon: "clock"},
				paletteItem{ID: "fresh:" + id, Title: display.FreshTask, Icon: "plus"})
		}
		v.Items = append(v.Items, paletteItem{ID: "edit:" + id, Title: display.RenameTask, Icon: "tag"})
		if strings.HasPrefix(v.Items[0].ID, "pane:") {
			v.Items[len(v.Items)-1].Subtitle = detail
		} else {
			v.Items[0].Subtitle = detail
		}
	default:
		return v, fmt.Errorf("invalid workspace target")
	}
	v.Items = append(v.Items, paletteItem{ID: "reveal:" + target, Title: "Show in Task Explorer", Icon: "branch"})
	return v.bounded(), nil
}

// Validate against the current menu, not a prefix or the old screen position.
// The layout scheduler also verifies status inside its operation lock.
func applyWorkspaceAction(s *layout.Scheduler, src origin, target, selected, name string) error {
	v, err := workspaceActions(s, src, target)
	if err != nil {
		return err
	}
	for _, choice := range v.Items {
		if choice.ID != selected {
			continue
		}
		action, id, _ := strings.Cut(selected, ":")
		switch action {
		case "here":
			result, err := s.OpenProject(src.Root)
			if err != nil {
				return err
			}
			return sessionFocusError(result.Session.ID, result.FocusErr)
		case "new":
			if strings.TrimSpace(name) == "" || strings.IndexFunc(name, unicode.IsControl) >= 0 {
				return fmt.Errorf("invalid task name")
			}
			rec, err := workspaceProject(s.Paths, src, target)
			if err != nil {
				return err
			}
			if strings.HasPrefix(target, "here:") {
				rec, err = s.Paths.RegisterProject(src.Root)
				if err != nil {
					return err
				}
			}
			return createProjectTask(s, rec, name)
		case "edit":
			_, err := s.RenameTask(state.ExactTask(id), name)
			return err
		case "reveal":
			return openManagerLayer(s.Client, manageOptions{
				SessionID: src.SessionID, WindowID: src.WindowID, Root: src.Root,
				StateDir: s.Paths.StateDir, ConfigDir: s.Paths.ConfigDir, Quiet: true, Reveal: target,
			})
		default:
			return applySelection(s, src, selected, name)
		}
	}
	return fmt.Errorf("selection no longer available")
}

// Re-resolve the source on every invocation. A directory change between
// the native prompt and confirmation must never redirect a project action.
func workspaceProject(paths config.Paths, src origin, target string) (config.ProjectRecord, error) {
	kind, id, _ := strings.Cut(target, ":")
	if kind == "project" {
		return registeredProject(paths, id, "")
	}
	projects, err := paths.ListProjects()
	if err != nil {
		return config.ProjectRecord{}, err
	}
	if p, ok := currentFolder(src, projects); ok && kind == "here" && p.Key == id {
		return p, nil
	}
	return config.ProjectRecord{}, fmt.Errorf("current folder changed")
}

func registeredProject(paths config.Paths, key, expectedRoot string) (config.ProjectRecord, error) {
	projects, err := paths.ListProjects()
	if err != nil {
		return config.ProjectRecord{}, err
	}
	for _, p := range projects {
		if p.Key == key && key != "" && p.Root != "" && (expectedRoot == "" || p.Root == expectedRoot) {
			return p, nil
		}
	}
	return config.ProjectRecord{}, fmt.Errorf("project %q no longer available", key)
}

// Status is a native pane picker. Only known states and the presence of a
// queue cross the prompt boundary. Detailed results stay in the terminal.
func statusPalette(s *layout.Scheduler, src origin) (palette, error) {
	v := palette{Title: "Team Status"}
	if src.Task != nil {
		reg, err := state.Snapshot(s.Paths.StateDir)
		if err != nil {
			return v, err
		}
		rows := collectStatus(s.Client, reg, nil, src.SessionID, src.WindowID)
		live := make(map[string]statusRow, len(rows))
		for _, row := range rows {
			if row.Status != "unavailable" && row.TaskKey() == src.Task.ID {
				live[row.Block] = row
			}
		}
		for _, p := range src.Task.ResumablePanes(false) {
			row, ok := live[p.BlockID]
			if !ok || p.Closed || p.BlockID == "" || p.Alias != row.Alias {
				continue
			}
			item := memberChoice(p)
			item.Detail = display.MemberActivity(row.Status, row.Phase).Label
			if row.Pending {
				item.Detail = paletteContext(item.Detail, "Pending")
			}
			v.Items = append(v.Items, item)
		}
	}
	v.Items = append(v.Items, paletteItem{ID: "status", Title: "Open Full Status", Icon: "document"})
	return v.bounded(), nil
}
