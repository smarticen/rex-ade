package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/display"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/terminal"
)

// Only display data and opaque selection IDs cross the native prompt boundary.
type palette struct {
	Title     string        `json:"title,omitempty"`
	Items     []paletteItem `json:"items"`
	Current   string        `json:"current,omitempty"`
	Automatic bool          `json:"automatic,omitempty"`
}

type paletteItem struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle,omitempty"`
	Detail   string `json:"detail,omitempty"`
	Icon     string `json:"icon"`
}

const (
	paletteLimit = 2000
	// Leave room for Rex's envelope, the title and a final Explorer row.
	promptBudget = 480 << 10
)

var explorerItem = paletteItem{ID: "manage", Title: "Open Task Explorer", Icon: "branch"}

// Rex checks both the number of items and the JSON byte count before it
// can show the picker. Keep complete choices and an escape to the full list.
func (v palette) bounded() palette {
	if len(v.Title)+len(v.Current) > 4096 {
		return palette{Items: []paletteItem{explorerItem}}
	}
	remaining := promptBudget
	for i, item := range v.Items {
		data, _ := json.Marshal(item)
		remaining -= len(data) + 1
		if remaining < 0 || (i == paletteLimit-1 && len(v.Items) > paletteLimit) {
			v.Items = append(v.Items[:i:i], explorerItem)
			break
		}
	}
	return v
}

// An ordinary Rex terminal can be the first entry point into ADE. Only
// offer its own directory, never one inferred from a forgotten task. This
// object is local to the prompt until the user opens it or creates a task.
func currentFolder(src origin, projects []config.ProjectRecord) (config.ProjectRecord, bool) {
	if src.Task != nil || !filepath.IsAbs(src.Root) {
		return config.ProjectRecord{}, false
	}
	key := config.ProjectKey(src.Root)
	for _, p := range projects {
		if p.Root == src.Root || p.Key == key {
			return config.ProjectRecord{}, false
		}
	}
	return config.ProjectRecord{Key: key, Root: src.Root}, true
}

func projectPalette(mode string, src origin, tasks []*state.Task, projects []config.ProjectRecord) palette {
	var view palette
	switch mode {
	case "switch":
		view.Title = "Quick Switch"
	case "workspace":
		view.Title = "Projects & Tasks"
	case "resume":
		view.Title = display.ResumeTask
	}
	seen := map[string]bool{}
	add := func(item paletteItem) bool {
		if len(view.Items) >= paletteLimit-1 || seen[item.ID] {
			return false
		}
		item.Title, item.Subtitle = terminal.Clean(item.Title), terminal.Clean(item.Subtitle)
		if strings.TrimSpace(item.Title) == "" {
			return false
		}
		seen[item.ID] = true
		view.Items = append(view.Items, item)
		return true
	}

	current, ordered, remaining := paletteTasks(src, tasks, mode == "workspace")
	if mode == "resume" {
		remaining = 0
	}
	if mode == "workspace" && current != nil {
		remaining++
	}
	if mode == "switch" && current != nil {
		view.Current = display.TaskTitle(current)
		view.Automatic = display.AutomaticName(current)
		if view.Automatic {
			project := display.ProjectName(current.Root, display.ProjectName(src.Root, current.Project))
			view.Current = paletteContext(project, view.Current)
		}
		for _, p := range current.ResumablePanes(false) {
			if !p.Closed && p.BlockID != "" {
				add(memberChoice(p))
			}
		}
		add(paletteItem{ID: "rename:" + current.ID, Title: display.RenameTask, Icon: "tag"})
	}

	var here string
	if mode == "workspace" && current == nil {
		if folder, ok := currentFolder(src, projects); ok {
			here = folder.Key
			projects = append(projects[:len(projects):len(projects)], folder)
		}
	}
	groups := display.GroupProjects(ordered, projects)
	labels := display.ProjectLabels(groups)
	display.PreferProject(groups, src.Root)

	// Reserve the last slot for Explorer. Even a large history in the
	// first project should leave room for other projects and live tasks.
	reserve := min(len(projects), max(0, (paletteLimit-1-len(view.Items)-remaining)/2))
	if mode == "resume" {
		reserve = 0
	}
	home, _ := os.UserHomeDir()
	now := time.Now()
	for _, group := range groups {
		if len(view.Items) >= paletteLimit-1 {
			break
		}
		p := group.Project
		name := labels[p.Root].Name
		if name == "" {
			name = display.ProjectName(p.Root, p.Key)
		}
		// Rex has no non-selectable headers. An unregistered directory
		// remains visible in each task's subtitle, with no Open action.
		nested := false
		if mode != "resume" && group.Registered && p.Root != "" && p.Key != "" && len(view.Items) < paletteLimit-1-remaining {
			item := projectChoice(p, home)
			if mode == "workspace" {
				item.Detail = ""
				if n := len(group.Tasks); n == 1 {
					item.Detail = "1 task"
				} else if n > 1 {
					item.Detail = fmt.Sprintf("%d tasks", n)
				}
			}
			if p.Key == here {
				item.ID, item.Detail = "here:"+here, "Current folder"
			}
			nested = add(item)
		}
		if nested && reserve > 0 {
			reserve--
		}
		for _, t := range group.Tasks {
			if t == current && mode != "workspace" || mode == "resume" && t.Status != state.TaskStatusClosed {
				continue
			}
			if len(view.Items) >= paletteLimit-1 {
				break
			}
			if t.Status == state.TaskStatusActive {
				remaining--
			} else if len(view.Items) >= paletteLimit-1-remaining-reserve {
				break
			}
			if mode == "workspace" {
				add(workspaceTask(t, name, nested, t == current, now))
			} else {
				add(taskChoice(t, name, nested, now))
			}
		}
	}
	distinguishRows(view.Items)
	view.Items = append(view.Items, explorerItem)
	return view.bounded()
}

// Keep the current task in the grouping input: its directory may be the
// only link between a legacy task and its project. It has no Focus row.
func paletteTasks(src origin, tasks []*state.Task, workspace bool) (current *state.Task, ordered []*state.Task, live int) {
	var closed []*state.Task
	seen := map[string]bool{}
	for _, t := range tasks {
		if t == nil || strings.TrimSpace(terminal.Clean(t.ID)) == "" || seen[t.ID] {
			continue
		}
		if t.Status == state.TaskStatusClosed && (workspace || t.HasLead()) {
			closed = append(closed, t)
			continue
		}
		if t.Status != state.TaskStatusActive || t.SessionID == "" || t.WindowID == "" {
			continue
		}
		if t.SessionID == src.SessionID && t.WindowID == src.WindowID {
			if current != nil || src.Task != nil && src.Task.ID != t.ID {
				continue
			}
			current = t
		} else {
			live++
		}
		seen[t.ID] = true
		ordered = append(ordered, t)
	}
	// A rename must not move old history ahead of recently closed work.
	sort.SliceStable(closed, func(i, j int) bool { return display.TaskTime(closed[i]).After(display.TaskTime(closed[j])) })
	for _, t := range closed {
		if !seen[t.ID] {
			seen[t.ID] = true
			ordered = append(ordered, t)
		}
	}
	return current, ordered, live
}

func projectChoice(p config.ProjectRecord, home string) paletteItem {
	parent := filepath.Dir(p.Root)
	if home != "" && (parent == home || strings.HasPrefix(parent, home+string(filepath.Separator))) {
		parent = "~" + parent[len(home):]
	}
	return paletteItem{ID: "project:" + p.Key, Title: display.ProjectName(p.Root, p.Root),
		Subtitle: terminal.Tail(terminal.Clean(parent), 48), Detail: "Open", Icon: "folder"}
}

func memberChoice(p state.TaskPane) paletteItem {
	item := paletteItem{ID: "pane:" + p.BlockID, Title: terminal.Clean(p.Alias), Subtitle: display.HarnessName(p.Harness), Detail: "Focus", Icon: "person"}
	if p.Lead {
		item.Icon = "star"
	}
	if p.Model != "" && p.Model != "default" && p.Model != p.Harness {
		item.Subtitle = paletteContext(item.Subtitle, terminal.Clean(p.Model))
	}
	return item
}

func paletteStamp(t *state.Task, now time.Time) string {
	when := display.LabelTime(t)
	if when.IsZero() {
		return ""
	}
	stamp := taskDate(when, now)
	if display.AutomaticName(t) && !strings.Contains(stamp, ":") {
		stamp += when.Local().Format(" 15:04")
	}
	return stamp
}

// In the Rex picker a subtitle doubles the row height. Give each parent a
// path, and use a single indented line for each child. The second prompt
// restores project context before the user can take action on a search hit.
func workspaceTask(t *state.Task, project string, nested, current bool, now time.Time) paletteItem {
	item := paletteItem{ID: "task:" + t.ID, Title: display.TaskTitleWithin(t, 23), Icon: "clock", Detail: paletteStamp(t, now)}
	if nested {
		item.Title = "    " + item.Title
	} else if item.Title != project {
		item.Subtitle = project
	}
	if t.Status == state.TaskStatusActive {
		item.Icon, item.Detail = "terminal", "Active"
		if current {
			item.Detail = "Current"
		}
	}
	return item
}

func taskChoice(t *state.Task, project string, nested bool, now time.Time) paletteItem {
	name := display.TaskTitle(t)
	if name == project {
		project = ""
	}
	if nested {
		name = "  " + name
	}
	// A single-step switch must identify the project even after filtering.
	project = paletteContext(project, paletteStamp(t, now))
	if t.Status == state.TaskStatusClosed {
		return paletteItem{ID: "resume:" + t.ID, Title: name, Subtitle: project, Detail: "Resume", Icon: "clock"}
	}
	return paletteItem{ID: "focus:" + t.ID, Title: name, Subtitle: project, Detail: "Focus", Icon: "terminal"}
}

func paletteContext(first, second string) string {
	if first == "" {
		return second
	}
	if second == "" {
		return first
	}
	return first + " · " + second
}

// Native choices share display hints with the manager, but the selected
// payload always carries the complete ID.
func distinguishRows(items []paletteItem) {
	groups := map[[4]string][]int{}
	for i, item := range items {
		key := [4]string{item.Title, item.Subtitle, item.Detail, item.Icon}
		groups[key] = append(groups[key], i)
	}
	for _, rows := range groups {
		if len(rows) < 2 {
			continue
		}
		ids := make([]string, len(rows))
		for i, row := range rows {
			_, ids[i], _ = strings.Cut(items[row].ID, ":")
		}
		for i, hint := range display.IDHints(ids) {
			item := &items[rows[i]]
			if strings.HasPrefix(item.ID, "task:") && item.Subtitle == "" {
				item.Detail = paletteContext(item.Detail, hint)
			} else {
				item.Subtitle = paletteContext(item.Subtitle, hint)
			}
		}
	}
}
