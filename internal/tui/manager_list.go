package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/smarticen/rex-ade/internal/display"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/terminal"
)

func taskStatus(t *state.Task) (label, color string) {
	switch t.Status {
	case state.TaskStatusActive:
		return "● Active", terminal.Good
	case state.TaskStatusArchived:
		return "Archived", terminal.Muted
	case state.TaskStatusClosed:
		return "Closed", terminal.Muted
	default:
		return terminal.Clean(t.Status), terminal.Muted
	}
}

func (f *frame) emptyText() string {
	if f.query != "" {
		return "No matches"
	}
	if len(f.tasks) == 0 {
		return "No tasks yet"
	}
	switch f.scope {
	case ScopeActive:
		return "No active tasks"
	case ScopeClosed:
		return "No closed tasks"
	case ScopeHere:
		return "No tasks in this directory"
	default:
		return "No tasks"
	}
}

func quantity(n int, unit string) string {
	if n != 1 {
		unit += "s"
	}
	return fmt.Sprintf("%d %s", n, unit)
}

// Abbreviate only the current user's home. Expanded details keep the exact path.
func shortPath(path string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if path == home {
			return "~"
		}
		if strings.HasPrefix(path, home+string(filepath.Separator)) {
			path = "~" + path[len(home):]
		}
	}
	return terminal.Clean(path)
}

func linkedPanes(panes []state.TaskPane) int {
	n := 0
	for _, p := range panes {
		if p.AgentSessionID != "" {
			n++
		}
	}
	return n
}

// The selection has its own ink. Recoloring it a second time with a
// status or date color would make the native blue highlight hard to read.
func (f *frame) rowLine(selected bool, width int, title, tail string) string {
	mark := "  "
	if selected {
		mark = "› "
	}
	start := terminal.Clip(mark, width)
	room := max(0, width-terminal.Width(start+tail))
	row := start + terminal.PadRight(terminal.Truncate(title, room), room) + tail
	if selected {
		return terminal.Band(f.color, terminal.Selected, row, width)
	}
	return terminal.Clip(row, width)
}

// The project heading stays visible through long lists. Leave a blank
// line between groups only when all rows can still fit.
func (f *frame) tree(y, x, width, height int) {
	total := len(f.nodes)
	if total == 0 {
		y += (height - 1) / 2
		msg := terminal.Truncate(f.emptyText(), width)
		f.align(y, x+(width-terminal.Width(msg))/2)
		f.write(y, terminal.Muted, msg)
		return
	}
	gaps := f.branches > 1 && height >= f.scopeCounts[f.scope]+2*f.branches-1 && !f.allFolded()
	f.listRows = height
	if gaps {
		f.listRows = total
	}
	f.clamp()

	draw := func(i int) {
		node := f.nodes[i]
		selected := i == f.selected
		hit := hitRow{box: rect{x + 1, y + 1, x + width, y + 1}, id: node.key(), index: i}
		f.align(y, x)
		if node.task == nil {
			if len(node.group.matched) > 0 {
				hit.foldEnd = x + min(width, 4)
			}
			f.write(y, "", f.projectLine(node.group, selected, width))
		} else {
			f.write(y, "", f.taskLine(node, selected, width))
		}
		f.rowHits = append(f.rowHits, hit)
		y++
	}
	offset := f.scroll
	if height > 1 && f.nodes[offset].task != nil {
		if f.selected >= offset+height-1 {
			offset++
		}
		if f.nodes[offset].task != nil {
			draw(f.nodes[offset].group.header)
			height--
		}
	}
	for i := offset; i < min(total, offset+height); i++ {
		if i != offset && gaps && f.nodes[i].task == nil {
			y++
		}
		draw(i)
	}
}

func (f *frame) projectLine(g *projectInfo, selected bool, width int) string {
	mark := "▾ "
	count := ""
	if len(g.matched) == 0 {
		mark = "  "
	} else if f.folds()[g.id] {
		mark = "▸ "
		if width >= 18 {
			count = fmt.Sprintf("  %d", len(g.matched))
		}
	}
	fallback := g.Project.Key
	if fallback == "" {
		fallback = "Other"
	}
	name := f.projectLabel(g.Project.Root, fallback, width-4-terminal.Width(count))
	title, dim := terminal.Text+terminal.Bold, terminal.Muted
	if selected {
		title, dim = terminal.Bold, ""
	}
	return f.rowLine(selected, width, f.style(dim, mark)+f.match(title, name)+f.style(dim, count), "")
}

func (f *frame) taskLine(row treeRow, selected bool, width int) string {
	t := row.task
	code, dim := terminal.Text, terminal.Muted
	if selected {
		code, dim = "", ""
	}
	indent := "    "
	if width < 24 {
		indent = "   "
	}
	// Show markers only where the scope does not already convey state.
	if width >= 19 && f.scope != ScopeClosed && f.scope != ScopeActive && f.showState {
		mark, ink := "  ", ""
		switch t.Status {
		case state.TaskStatusActive:
			mark, ink = "● ", terminal.Good
		case state.TaskStatusArchived:
			mark, ink = "◇ ", terminal.Muted
		}
		if selected {
			ink = ""
		}
		indent = indent[2:] + f.style(ink, mark)
	}
	room := width - 2 - terminal.Width(indent)
	tag := ""
	if id := f.tags[t]; id != "" && room >= 8 {
		tag = " " + terminal.Truncate(id, min(room-4, 9))
		room -= terminal.Width(tag)
	}
	stamp := f.stamp(t, room)
	tail := ""
	if stamp != "" {
		if width < 24 {
			tail = f.style(dim, " "+stamp)
		} else {
			tail = f.style(dim, "  "+stamp+" ")
		}
		room -= terminal.Width(tail)
	}
	title := f.match(code, terminal.Truncate(f.titles[t], room))
	if tag != "" {
		title += f.match(dim, tag)
	}
	return f.rowLine(selected, width, indent+title, tail)
}

func (f *frame) stamp(t *state.Task, room int) string {
	when := display.LabelTime(t)
	if when.IsZero() {
		return ""
	}
	when, now := when.Local(), f.nowFn().Local()
	sameDay := when.Year() == now.Year() && when.YearDay() == now.YearDay()
	if display.AutomaticName(t) {
		if room < 8 {
			return ""
		}
		if sameDay || room < 24 {
			return when.Format("15:04")
		}
		if when.Year() != now.Year() && room >= 30 {
			return when.Format("Jan 2 2006 15:04")
		}
		return when.Format("Jan 2 15:04")
	}
	if room < 23 {
		return ""
	}
	if sameDay {
		return when.Format("15:04")
	}
	if when.Year() != now.Year() {
		return when.Format(time.DateOnly)
	}
	return when.Format("Jan 2")
}
