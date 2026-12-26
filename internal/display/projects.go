package display

import (
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/terminal"
)

// ProjectGroup is a presentation snapshot. A task's historical directory
// can supply a heading, but never grants permission to open or forget it.
type ProjectGroup struct {
	Project    config.ProjectRecord
	Registered bool
	Tasks      []*state.Task
}

// GroupProjects preserves the order of projects and live tabs. Historical
// rows follow their displayed times. Registered projects without tasks follow.
// Paths win over stale keys. A record with only a key can join a known root
// only when that key points to exactly one directory.
func GroupProjects(tasks []*state.Task, projects []config.ProjectRecord) []ProjectGroup {
	type identity struct{ root, key string }
	roots := map[string]string{}
	remember := func(root, key string) {
		if root == "" || key == "" {
			return
		}
		root = filepath.Clean(root)
		if previous, ok := roots[key]; ok && previous != root {
			roots[key] = ""
		} else {
			roots[key] = root
		}
	}
	for _, p := range projects {
		remember(p.Root, p.Key)
	}
	for _, t := range tasks {
		if t != nil {
			remember(t.Root, t.Project)
		}
	}
	identify := func(root, key string) identity {
		if root == "" {
			root = roots[key]
		}
		if root != "" {
			return identity{root: filepath.Clean(root)}
		}
		return identity{key: key}
	}
	registered := make(map[identity]config.ProjectRecord, len(projects))
	for _, p := range projects {
		registered[identify(p.Root, p.Key)] = p
	}
	index := make(map[identity]int, len(projects))
	groups := make([]ProjectGroup, 0, len(projects))
	group := func(root, key string) *ProjectGroup {
		id := identify(root, key)
		if i, ok := index[id]; ok {
			return &groups[i]
		}
		rec, ok := registered[id]
		if !ok {
			rec = config.ProjectRecord{Root: id.root, Key: key}
		}
		index[id] = len(groups)
		groups = append(groups, ProjectGroup{Project: rec, Registered: ok})
		return &groups[len(groups)-1]
	}
	for _, t := range tasks {
		if t != nil {
			g := group(t.Root, t.Project)
			g.Tasks = append(g.Tasks, t)
		}
	}
	for _, p := range projects {
		group(p.Root, p.Key)
	}
	for _, g := range groups {
		orderHistory(g.Tasks)
	}
	return groups
}

// PreferProject puts the invoking terminal's project first without changing
// the order of the other projects or altering the persisted registry.
func PreferProject(groups []ProjectGroup, root string) {
	if root == "" {
		return
	}
	root = filepath.Clean(root)
	for i, g := range groups {
		if g.Project.Root == root {
			copy(groups[1:i+1], groups[:i])
			groups[0] = g
			return
		}
	}
}

// Only reorder closed rows. Keep live and archived tabs in their original
// slots. A batch close gives unrelated tabs identical activity timestamps,
// so automatic names use creation time in both the label and the ordering.
func orderHistory(tasks []*state.Task) {
	if len(tasks) < 2 {
		return
	}
	type entry struct {
		task  *state.Task
		stamp time.Time
	}
	history := make([]entry, 0, len(tasks))
	for _, t := range tasks {
		if t.Status == state.TaskStatusClosed {
			history = append(history, entry{t, LabelTime(t)})
		}
	}
	slices.SortStableFunc(history, func(a, b entry) int { return b.stamp.Compare(a.stamp) })
	for i, t := range tasks {
		if t.Status == state.TaskStatusClosed {
			tasks[i] = history[0].task
			history = history[1:]
		}
	}
}

// ProjectLabel keeps the directory basename and a stable fallback for narrow cells.
type ProjectLabel struct {
	Name, Base, Tag string
}

// ProjectLabels extends only colliding basenames one parent at a time.
// Tasks in a directory share a label across sorting and filtering.
func ProjectLabels(groups []ProjectGroup) map[string]ProjectLabel {
	paths := make(map[string]string, len(groups))
	for _, g := range groups {
		if root := g.Project.Root; root != "" {
			paths[root] = filepath.Clean(root)
		}
	}
	labels := make(map[string]ProjectLabel, len(paths))
	counts := map[string]int{}
	for root := range paths {
		base := ProjectName(root, "")
		labels[root] = ProjectLabel{Name: base, Base: base}
		counts[base]++
	}
	for len(paths) > 0 {
		next := map[string]int{}
		for root, path := range paths {
			label := labels[root]
			if counts[label.Name] <= 1 {
				delete(paths, root)
				continue
			}
			if label.Tag == "" {
				key := config.ProjectKey(root)
				label.Tag = key[strings.LastIndexByte(key, '-')+1:]
			}
			parent := filepath.Dir(path)
			if parent == path || parent == "." {
				delete(paths, root)
			} else {
				label.Name = filepath.Join(terminal.Clean(filepath.Base(parent)), label.Name)
				paths[root] = parent
			}
			labels[root] = label
			next[label.Name]++
		}
		counts = next
	}
	return labels
}
