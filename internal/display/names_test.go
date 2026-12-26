package display

import (
	"strings"
	"testing"
	"time"

	"github.com/smarticen/rex-ade/internal/state"
)

func TestTaskName(t *testing.T) {
	id := "window-01ab0001-aaaa-7000-8000-000000005c11"
	for _, tc := range []struct {
		task *state.Task
		want string
	}{
		{nil, ""},
		{&state.Task{ID: id, Name: id, Root: "/dev/demo"}, "demo"},
		{&state.Task{ID: "window-next", Name: id, Root: "/dev/demo"}, "demo"},
		{&state.Task{ID: id, Name: "window-layout", Root: "/dev/demo"}, "window-layout"},
		{&state.Task{ID: id}, "01ab0001"},
		{&state.Task{ID: "build"}, "build"},
		{&state.Task{ID: "build", Name: " 编译\x1b[2J "}, "编译"},
		{&state.Task{ID: id, Root: "/foo/\x1b]52;c;test\a中"}, "中"},
	} {
		if got := TaskName(tc.task); got != tc.want {
			t.Errorf("TaskName(%+v) = %q; want %q", tc.task, got, tc.want)
		}
	}
}

func TestTaskTitleKeepsUserLabelsAndPrefersCreationTime(t *testing.T) {
	created := time.Date(2001, 4, 9, 14, 5, 0, 0, time.Local)
	updated := created.Add(time.Hour)
	id := "window-01ab0001-aaaa-7000-8000-000000005c11"
	task := &state.Task{ID: id, Name: "window-ffffffff-1111-2222-3333-444444444444", CreatedAt: created, UpdatedAt: updated}
	if got := TaskTitle(task); got != "Untitled" || LabelTime(task) != created || TaskTime(task) != updated || CompactStamp(task, 5) != "14:05" {
		t.Fatal(got)
	}
	task.CreatedAt = time.Time{}
	if got := TaskTitle(task); got != "Untitled" || LabelTime(task) != updated || CompactStamp(task, 12) != "Apr 9 15:05" {
		t.Fatal(got)
	}
	task.UpdatedAt = time.Time{}
	if got := TaskTitle(task); got != "Untitled" || !LabelTime(task).IsZero() || CompactStamp(task, 12) != "" {
		t.Fatal(got)
	}
	task.Name = "window-layout"
	if AutomaticName(task) || TaskTitle(task) != task.Name {
		t.Fatal("manual title hidden")
	}
	task.ID, task.Name = "build", ""
	if AutomaticName(task) || TaskTitle(task) != "build" {
		t.Fatal("named task ID hidden")
	}
}

func TestIDHintsComeFromSearchableDistinctPartsOfIDs(t *testing.T) {
	ids := []string{"window-01ab0001-aaaa-7000-8000-000000005c11", "window-01ab0001-aaaa-7000-8000-000000005c12"}
	for _, group := range [][]string{ids, {"window-01ab0001-aaaa-7000-8000-000000005c11", "window-01ab0001-bbbb-7000-8000-000000005c11"}, {"build:remote", "build:local"}} {
		hints := IDHints(group)
		if len(hints) != 2 || hints[0] == hints[1] {
			t.Fatalf("ambiguous hints %v", hints)
		}
		for i, hint := range hints {
			if hint == "" || !strings.Contains(group[i], hint) {
				t.Fatalf("invalid hint %q for %s", hint, group[i])
			}
		}
	}
}

func TestTaskTitleUsesOnlySavedDisplayMetadata(t *testing.T) {
	task := &state.Task{ID: "window-abc", Root: "/work/app", WorkDir: "/work/app", Status: state.TaskStatusClosed,
		Panes: []state.TaskPane{
			{Lead: true, Alias: "@lead", Harness: "codex", AgentSessionID: "sensitive"},
			{Alias: "@old", Closed: true},
		},
	}
	check := func(want string) {
		t.Helper()
		if got := TaskTitle(task); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	check("Codex")
	task.Panes[0].Alias = "@designer"
	check("@designer")
	task.Panes = append(task.Panes, state.TaskPane{Alias: "@reviewer"}, state.TaskPane{Alias: "@审核\x1b[2J"}, state.TaskPane{Alias: "@audit"})
	check("@reviewer · @审核 +1")
	if got := TaskTitleWithin(task, 12); got != "@reviewer +2" {
		t.Fatal(got)
	}
	task.WorkDir = "/work/app/.worktrees/header"
	check("header")
	task.Name = "Chosen"
	check("Chosen")
	task.ClosedAt, task.UpdatedAt = time.Unix(40, 0), time.Unix(60, 0)
	if TaskTime(task) != task.ClosedAt || TaskTime(nil) != (time.Time{}) || TaskTitle(nil) != "" {
		t.Fatal("wrong fallback")
	}
	task.Status = state.TaskStatusActive
	if TaskTime(task) != task.UpdatedAt {
		t.Fatal("used stale close time")
	}
}

func TestWindowIDHintsIncludeReuseSuffix(t *testing.T) {
	const id = "window-01ab0001-aaaa-7000-8000-000000005c11"
	ids := []string{id, id + "-2", id + "-35"}
	got := IDHints(ids)
	for i, want := range []string{"5c11", "11-2", "1-35"} {
		if got[i] != want || !strings.Contains(ids[i], got[i]) {
			t.Fatalf("unsearchable hint %q for %q", got[i], ids[i])
		}
	}
	if AutomaticName(&state.Task{ID: id, Name: id + "-35"}) {
		t.Fatal("changed a manually named task")
	}
}
