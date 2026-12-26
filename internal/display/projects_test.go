package display

import (
	"maps"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/state"
)

func TestGroupProjectsPreservesOrderWithoutRevivingOldRegistrations(t *testing.T) {
	tasks := []*state.Task{
		{ID: "t1", Root: "/work/app", Project: "live"}, nil,
		{ID: "old", Root: "/archive/app", Project: "moved"},
		{ID: "t2", Project: "live"},
		{ID: "other", Root: "/archive/app/.", Project: "changed"},
		{ID: "unknown", Project: "moved"},
	}
	groups := GroupProjects(tasks, []config.ProjectRecord{{Key: "moved", Root: "/new/app"}, {Key: "live", Root: "/work/app"}, {Key: "empty", Root: "/empty"}})
	if len(groups) != 5 || !groups[0].Registered || groups[0].Project.Key != "live" || len(groups[0].Tasks) != 2 || groups[0].Tasks[1].ID != "t2" {
		t.Fatalf("order or legacy membership: %+v", groups)
	}
	if groups[1].Registered || len(groups[1].Tasks) != 2 || groups[1].Project.Root != filepath.Clean("/archive/app") || groups[2].Registered || groups[2].Project.Root != "" {
		t.Fatalf("stale key attached to new registration: %+v", groups)
	}
	if !groups[3].Registered || groups[3].Project.Key != "moved" || len(groups[3].Tasks) != 0 || groups[4].Project.Key != "empty" {
		t.Fatalf("lost empty registration: %+v", groups)
	}
}

func TestProjectLabelsExtendOnlyAmbiguousDirectories(t *testing.T) {
	roots := []string{"/usr/east/services/api", "/usr/west/services/api", "/usr/app/api", "/usr/docs"}
	var groups []ProjectGroup
	for _, root := range roots {
		groups = append(groups, ProjectGroup{Project: config.ProjectRecord{Root: root}})
	}
	labels := ProjectLabels(groups)
	for i, want := range []string{"east/services/api", "west/services/api", "app/api", "docs"} {
		got := labels[roots[i]]
		if got.Name != filepath.FromSlash(want) || got.Base != filepath.Base(roots[i]) || (got.Tag == "") != (i == 3) {
			t.Fatalf("%q got %+v, want %q", roots[i], got, want)
		}
	}
	slices.Reverse(groups)
	if !maps.Equal(labels, ProjectLabels(groups)) {
		t.Fatal("labels changed on reorder")
	}
}

func TestHistoryFollowsVisibleTimeWithoutMovingLiveTabs(t *testing.T) {
	base := time.Unix(500, 0)
	a := &state.Task{ID: "window-old", Root: "/app", Status: state.TaskStatusClosed, CreatedAt: base, ClosedAt: base.Add(10 * time.Hour)}
	b := a.Clone()
	b.ID = "window-new"
	b.CreatedAt = base.Add(2 * time.Hour)
	b.ClosedAt = base.Add(3 * time.Hour)
	c := a.Clone()
	c.ID, c.Name, c.ClosedAt = "named", "Manual", base.Add(time.Hour)
	live := &state.Task{ID: "live", Root: "/app", Status: state.TaskStatusActive}
	input := []*state.Task{a, live, c, b}
	got := GroupProjects(input, nil)[0].Tasks
	if !slices.Equal(got, []*state.Task{b, live, c, a}) || input[0] != a {
		t.Fatalf("visible order %v, input %v", got, input)
	}
}
