package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/state"
)

func TestPalettePrioritizesTeamAndShowsRestoreTime(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	root := filepath.Join(home, "console")
	const currentID = "window-01aa0000-aaaa-aaaa-aaaa-000000000001"
	then := time.Date(2001, 4, 9, 14, 5, 0, 0, time.Local)
	src := origin{SessionID: "s", WindowID: "w", Root: root}
	current := &state.Task{
		ID: currentID, Root: root, SessionID: "s", WindowID: "w", Status: state.TaskStatusActive,
		Name: "window-01aa0000-aaaa-aaaa-aaaa-000000000002", CreatedAt: then,
		Panes: []state.TaskPane{
			{Alias: "@dev", Harness: "claude", Model: "sonnet", BlockID: "b"},
			{Alias: "@lead", Lead: true, Harness: "codex", Model: "default", BlockID: "a"},
			{Alias: "@old", BlockID: "gone", Closed: true},
		},
	}
	active := &state.Task{ID: "live", Name: "Review", Root: root, Status: state.TaskStatusActive, SessionID: "s", WindowID: "other"}
	closed := &state.Task{ID: "api", Name: "Search", Root: root, Status: state.TaskStatusClosed, ClosedAt: then, Panes: []state.TaskPane{{Lead: true, Closed: true}}}
	older := closed.Clone()
	older.ID, older.Name, older.ClosedAt, older.UpdatedAt = "db", "Migration", then.AddDate(0, 0, -1), then.AddDate(0, 0, 1)
	tasks := []*state.Task{older, current, closed, active}
	got := projectPalette("switch", src, tasks, []config.ProjectRecord{{Key: "here", Root: root}})
	if got.Title != "Quick Switch" || !got.Automatic || got.Current != "console · @dev" || tasks[0] != older {
		t.Fatal(got.Current, tasks)
	}
	want := []paletteItem{
		{"pane:a", "@lead", "Codex", "Focus", "star"},
		{"pane:b", "@dev", "Claude · sonnet", "Focus", "person"},
		{"rename:" + currentID, "Rename Task…", "", "", "tag"},
		{"project:here", "console", "~", "Open", "folder"},
		{"focus:live", "  Review", "console", "Focus", "terminal"},
		{"resume:api", "  Search", "console · Apr 9 2001", "Resume", "clock"},
		{"resume:db", "  Migration", "console · Apr 8 2001", "Resume", "clock"},
		{"manage", "Open Task Explorer", "", "", "branch"},
	}
	if len(got.Items) != len(want) {
		t.Fatal(got.Items)
	}
	for i, item := range got.Items {
		if item != want[i] {
			t.Errorf("row %d: got %+v, want %+v", i, item, want[i])
		}
	}
}

func TestPaletteAvoidsDuplicateNamesAndHandlesSharedUUIDPrefixes(t *testing.T) {
	const prefix = "window-01ab0055-aaaa-aaaa-aaaa-"
	closed := func(id, root string) *state.Task {
		return &state.Task{ID: prefix + id, Root: root, Status: state.TaskStatusClosed, Panes: []state.TaskPane{{Lead: true}}}
	}
	tasks := []*state.Task{
		closed("000000000001", "/one/site"), closed("000000000002", "/one/site"), closed("000000000003", "/two/site"),
	}
	view := projectPalette("switch", origin{}, tasks, nil)
	if len(view.Items) != 4 {
		t.Fatal(view.Items)
	}
	seen := map[string]bool{}
	for i, item := range view.Items[:3] {
		if item.ID != "resume:"+tasks[i].ID || item.Title != "Untitled" || !strings.Contains(item.Subtitle, "site") ||
			strings.Contains(item.Subtitle, "window-") || seen[item.Subtitle] {
			t.Fatalf("unclear choice %+v", item)
		}
		seen[item.Subtitle] = true
	}
	if !strings.HasPrefix(view.Items[0].Subtitle, filepath.Join("one", "site")+" · ") || view.Items[2].Subtitle != filepath.Join("two", "site") {
		t.Fatal(view.Items)
	}

	// The prefix and suffix can both coincide. The action still has to be
	// identifiable even when this requires the complete key.
	tasks[1].ID = strings.Replace(tasks[0].ID, "-aaaa-", "-bbbb-", 1)
	view = projectPalette("switch", origin{}, tasks[:2], nil)
	if view.Items[0].Subtitle == view.Items[1].Subtitle {
		t.Fatal(view.Items)
	}
}

func TestPaletteKeepsProjectsAndTasksTogether(t *testing.T) {
	projects := []config.ProjectRecord{
		{Key: "other", Root: "/two/site"}, {Key: "empty", Root: "/empty"}, {Key: "here", Root: "/one/site"},
	}
	then := time.Date(2001, 4, 9, 14, 5, 0, 0, time.Local)
	legacy := &state.Task{ID: "window-00000000-aaaa-aaaa-aaaa-000000000001", Project: "other",
		Status: state.TaskStatusClosed, Panes: []state.TaskPane{{Lead: true}}, CreatedAt: then, UpdatedAt: then.Add(time.Hour)}
	// A task's historical path takes precedence over its stale project key.
	unlisted := &state.Task{ID: "offline", Name: "Import", Project: "here", Root: "/old/repo",
		Status: state.TaskStatusClosed, Panes: []state.TaskPane{{Lead: true}}}
	tasks := []*state.Task{
		{ID: "first", Name: "Inspect", Root: "/two/site", Status: state.TaskStatusActive, SessionID: "s", WindowID: "a"},
		legacy, unlisted,
		{ID: "second", Name: "Inspect", Root: "/one/site", Status: state.TaskStatusActive, SessionID: "s", WindowID: "b"},
		{ID: "history", Name: "中文", Root: "/one/site", Status: state.TaskStatusClosed, Panes: []state.TaskPane{{Lead: true}}},
		unlisted, legacy,
	}
	view := projectPalette("switch", origin{Root: "/one/site"}, tasks, append(projects, projects[0]))
	want := []string{"project:here", "focus:second", "resume:history", "project:other", "focus:first",
		"resume:" + legacy.ID, "resume:offline", "project:empty", "manage"}
	if len(view.Items) != len(want) {
		t.Fatal(view.Items)
	}
	for i, id := range want {
		if view.Items[i].ID != id {
			t.Fatalf("row %d: want %q, got %+v", i, id, view.Items)
		}
	}
	for _, i := range []int{1, 2, 4, 5} {
		parent := "one"
		if i > 2 {
			parent = "two"
		}
		item := view.Items[i]
		subtitle := filepath.Join(parent, "site")
		if i == 5 {
			subtitle += " · Apr 9 2001 14:05"
		}
		if !strings.HasPrefix(item.Title, "  ") || item.Subtitle != subtitle {
			t.Fatalf("task not identifiable after filtering: %+v", item)
		}
	}
	if view.Items[5].Title != "  Untitled" || view.Items[6].Title != "Import" || view.Items[6].Subtitle != "repo" {
		t.Fatal(view.Items)
	}
}

func TestPaletteUsesCurrentTaskForLegacyMembershipWithoutOfferingItTwice(t *testing.T) {
	current := &state.Task{ID: "live", Name: "Working", Project: "repo-abc123", Root: "/work/repo",
		Status: state.TaskStatusActive, SessionID: "s", WindowID: "w"}
	legacy := &state.Task{ID: "old", Name: "History", Project: current.Project,
		Status: state.TaskStatusClosed, Panes: []state.TaskPane{{Lead: true}}}
	stale := legacy.Clone()
	stale.ID = current.ID
	src := origin{SessionID: "s", WindowID: "w", Root: current.Root, Task: current}
	view := projectPalette("switch", src, []*state.Task{stale, current, legacy, current}, nil)
	if view.Automatic || view.Current != "Working" || len(view.Items) != 3 || view.Items[0].ID != "rename:live" ||
		view.Items[1].ID != "resume:old" || view.Items[1].Subtitle != "repo" || view.Items[2].ID != "manage" {
		t.Fatal(view)
	}
}

func TestPaletteReservesManagerAndProjectsInLongHistory(t *testing.T) {
	var tasks []*state.Task
	var projects []config.ProjectRecord
	for i := 0; i < paletteLimit+50; i++ {
		id := fmt.Sprintf("task-%d", i)
		tasks = append(tasks, &state.Task{ID: id, Status: state.TaskStatusClosed, Panes: []state.TaskPane{{Lead: true}}})
		projects = append(projects, config.ProjectRecord{Key: id, Root: filepath.Join("/library", id)})
	}
	tasks = append(tasks, nil, &state.Task{ID: "live", SessionID: "s", WindowID: "w", Status: state.TaskStatusActive})
	view := projectPalette("switch", origin{}, tasks, projects)
	if len(view.Items) != paletteLimit || view.Items[0].ID != "focus:live" || view.Items[paletteLimit-1].ID != "manage" {
		t.Fatal("missing shortcuts or invalid native list length")
	}
	seen := map[string]bool{}
	for _, item := range view.Items {
		if item.ID == "" || seen[item.ID] || item.Title == "" {
			t.Fatal("invalid native choice", item)
		}
		seen[item.ID] = true
	}
	if !seen["project:task-0"] || !seen["resume:task-0"] {
		t.Fatal("unbalanced overflow", len(seen))
	}

	// A large current project should not crowd out another project's
	// live window or separate the window from its project.
	for _, task := range tasks[:paletteLimit+50] {
		task.Root = projects[0].Root
	}
	tasks[len(tasks)-1].Root = projects[1].Root
	view = projectPalette("switch", origin{Root: projects[0].Root}, tasks, projects[:2])
	if len(view.Items) != paletteLimit || view.Items[0].ID != "project:task-0" || view.Items[1].ID != "resume:task-0" ||
		view.Items[paletteLimit-3].ID != "project:task-1" || view.Items[paletteLimit-2].ID != "focus:live" ||
		view.Items[paletteLimit-1].ID != "manage" {
		t.Fatal("long history displaced live window or its project")
	}
}

func TestPaletteEmptyAndUnusableChoices(t *testing.T) {
	tasks := []*state.Task{
		nil, {ID: "archived", Status: state.TaskStatusArchived, Panes: []state.TaskPane{{Lead: true}}},
		{ID: "unbound", Status: state.TaskStatusActive}, {ID: "empty", Status: state.TaskStatusClosed},
		{ID: " \n ", Status: state.TaskStatusClosed, Panes: []state.TaskPane{{Lead: true}}},
	}
	view := projectPalette("switch", origin{}, tasks, []config.ProjectRecord{{}, {Key: "missing-root"}})
	if len(view.Items) != 1 || view.Items[0].ID != "manage" || view.Current != "" {
		t.Fatal(view)
	}
}

func TestWorkspaceCompactChildrenPreserveIdentity(t *testing.T) {
	const id = "window-01ab0001-aaaa-7000-8000-000000005c11"
	const root = "/work/tools"
	created := time.Date(2001, 4, 9, 14, 5, 0, 0, time.Local)
	a := &state.Task{ID: id, Root: root, Status: state.TaskStatusClosed, CreatedAt: created,
		Panes: []state.TaskPane{{Lead: true, Harness: "codex"}}}
	b := a.Clone()
	b.ID += "-2"
	v := projectPalette("workspace", origin{}, []*state.Task{a, b}, []config.ProjectRecord{{Root: root, Key: "tools"}})
	if len(v.Items) != 4 || v.Items[0].Subtitle == "" || v.Items[0].Detail != "2 tasks" {
		t.Fatal(v)
	}
	for i, task := range []*state.Task{a, b} {
		got := v.Items[i+1]
		if got.ID != "task:"+task.ID || got.Title != "    Codex" || got.Subtitle != "" || got.Detail != "Apr 9 2001 14:05 · "+[]string{"5c11", "11-2"}[i] {
			t.Fatalf("child %d: %+v", i, got)
		}
	}
}
