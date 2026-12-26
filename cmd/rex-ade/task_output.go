package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/smarticen/rex-ade/internal/display"
	"github.com/smarticen/rex-ade/internal/layout"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/team"
	"github.com/smarticen/rex-ade/internal/terminal"
	"github.com/smarticen/rex-ade/internal/tui"
)

// Only display a shortened window key when it identifies one task across all
// filters and states. Index once so a long list of matching UUID prefixes
// never has to resolve and sort the same ambiguous candidates for each row.
type taskKeys map[string]string

var prefixWidths = [...]int{15, 20, 25}

func indexTaskKeys(all []*state.Task) taskKeys {
	keys := make(taskKeys, len(all))
	register := func(value, owner string) {
		key := strings.ToUpper(value)
		if other, ok := keys[key]; ok && other != owner {
			owner = ""
		}
		keys[key] = owner
	}
	for _, t := range all {
		if t == nil {
			continue
		}
		for _, field := range []string{t.ID, t.Name, t.WindowID} {
			if field == "" {
				continue
			}
			s := strings.ToLower(field)
			register(s, t.ID)
			if strings.HasPrefix(s, "window-") {
				for _, n := range prefixWidths {
					register(terminal.Clip(s, n), t.ID)
				}
			}
		}
	}
	return keys
}

func (keys taskKeys) selector(t *state.Task, label string) string {
	unique := func(s string) bool { return keys[strings.ToUpper(strings.ToLower(s))] == t.ID }
	reserved := func(s string) bool { return strings.HasPrefix(s, "id:") || strings.HasPrefix(s, "-") }
	if label != "" && !reserved(label) && (label == t.ID || label == t.Name && unique(label)) {
		return ""
	}
	id := terminal.Clean(t.ID)
	if reserved(id) {
		return state.ExactTask(id)
	}
	if strings.HasPrefix(id, "window-") {
		for _, n := range prefixWidths {
			key := terminal.Clip(id, n)
			if unique(key) {
				return key
			}
		}
	}
	return id
}

func taskDate(at, now time.Time) string {
	if at.IsZero() {
		return "—"
	}
	at = at.Local()
	now = now.Local()
	if at.Year() != now.Year() {
		return at.Format("Jan 2 2006")
	}
	if at.YearDay() != now.YearDay() {
		return at.Format("Jan 2")
	}
	return at.Format("15:04")
}

// Keep the time next to the activity it describes. The minute matters when
// several tabs share a name, even if they were closed on a previous day.
func taskStamp(at, now time.Time) string {
	if at.IsZero() {
		return ""
	}
	at = at.Local()
	if at.Year() != now.Local().Year() {
		return at.Format("Jan 2, 2006 15:04")
	}
	return at.Format("Jan 2 15:04")
}

// Only show a restore plan when it changes what the user will get.
func restoreNote(t *state.Task, options tui.RestoreOptions) string {
	if t.Status != state.TaskStatusClosed {
		return ""
	}
	if !t.HasLead() {
		return "no saved lead"
	}
	if options.Fresh {
		return "fresh"
	}
	panes := options.Panes(t)
	linked := 0
	for _, p := range panes {
		if p.AgentSessionID != "" {
			linked++
		}
	}
	if linked == len(panes) && !options.AllPanes {
		return ""
	}
	return fmt.Sprintf("%d/%d linked", linked, len(panes))
}

// Both the task list and the fallback resume prompt use the same project
// order. Reserve space for state first, moving the date below on narrow TTYs.
func (c *console) tasks(tasks, all []*state.Task, restore tui.RestoreOptions) {
	groups := display.GroupProjects(tasks, nil)
	keys := indexTaskKeys(all)
	labels := display.ProjectLabels(groups)
	now := time.Now()
	stateWidth, stampWidth := 0, 0
	for _, t := range tasks {
		if t == nil {
			continue
		}
		stateWidth = max(stateWidth, terminal.Width(t.Status))
		stampWidth = max(stampWidth, len(taskStamp(display.LabelTime(t), now)))
	}
	width := max(1, c.width-4-stateWidth)
	inline := stampWidth > 0 && width-stampWidth-2 >= 18
	if inline {
		width -= stampWidth + 2
	}
	for i, group := range groups {
		if i > 0 {
			c.line("")
		}
		label := labels[group.Project.Root]
		name := label.Base
		if name == "" {
			name = terminal.Clean(group.Project.Key)
		}
		if name == "" {
			name = "Unassigned"
		}
		parent := ""
		if label.Tag != "" {
			parent = filepath.Dir(label.Name)
		}
		c.heading(name, parent)
		for _, t := range group.Tasks {
			title := display.TaskTitle(t)
			key := keys.selector(t, title)
			if key == title {
				key = ""
			} else if key == t.ID && strings.EqualFold(title, key) {
				key = state.ExactTask(key)
			}
			if key == "" && terminal.Width(title) > width {
				key = keys.selector(t, "")
			}
			left := c.ink(terminal.Text, terminal.Truncate(title, width))
			key = c.ink(terminal.Muted, key)
			note := c.ink(terminal.Subtle, restoreNote(t, restore))
			for _, detail := range []*string{&key, &note} {
				if *detail != "" && terminal.Width(left)+terminal.Width(*detail)+2 <= width {
					left += "  " + *detail
					*detail = ""
				}
			}
			status := c.ink(stateInk(t.Status), t.Status)
			line := "  " + terminal.PadRight(left, width) + "  " + status
			stamp := c.ink(terminal.Muted, taskStamp(display.LabelTime(t), now))
			if inline && stamp != "" {
				line = terminal.PadRight(line, c.width-terminal.Width(stamp)) + stamp
				stamp = ""
			}
			c.line(line)
			c.pair("", key, note, stamp)
		}
	}
}

func (c *console) taskInfo(t *state.Task, online bool, resolved team.Resolved) {
	title := display.TaskTitle(t)
	status := t.Status
	if !online && status == state.TaskStatusActive {
		status = "active (cached)"
	}
	c.heading(title, status)
	if t.Status != state.TaskStatusActive && !t.HasLead() {
		c.line("  " + c.ink(terminal.Warn, "No saved lead"))
	}
	if len(t.Panes) > 0 {
		c.section("Conversations")
	}
	for _, p := range t.Panes {
		harness := strings.TrimSpace(display.HarnessName(p.Harness) + " " + p.Model)
		note := ""
		if p.AgentSessionID == "" {
			note = "no link"
		}
		if p.Closed && (t.Status == state.TaskStatusActive || !p.Lead) {
			note = "closed earlier"
		}
		c.pair("  "+c.ink(terminal.Text, p.Alias), c.ink(terminal.Subtle, harness), c.ink(terminal.Muted, note))
		c.memberField("Chat", p.AgentSessionID)
		if t.Status == state.TaskStatusActive && !p.Closed {
			c.memberField("Pane", p.BlockID)
		}
	}
	c.section("Details")
	if t.ID != title {
		c.field("Task ID", t.ID)
	}
	c.field("Project", t.Root)
	if t.WorkDir != t.Root {
		c.field("Work dir", t.WorkDir)
	}
	if resolved.Path != "" {
		label := string(resolved.Scope)
		if !resolved.Exists {
			label = "blank"
		}
		c.field("Team", resolved.Path+" ("+label+")")
	}
	parts := []string{"No board"}
	if t.Layout.ShowBoard {
		parts[0] = "Board"
		if t.Layout.BoardRatio > 0 {
			parts[0] += fmt.Sprintf(" %d%%", t.Layout.BoardRatio)
		}
	}
	if t.Layout.KeepShell {
		parts = append(parts, "keep shell")
	}
	c.field("Layout", strings.Join(parts, ", "))
	const full = "2006-01-02 15:04 MST"
	if !t.UpdatedAt.IsZero() && !t.UpdatedAt.Equal(t.ClosedAt) {
		c.field("Updated", t.UpdatedAt.Local().Format(full))
	}
	if !t.ClosedAt.IsZero() {
		c.field("Closed", t.ClosedAt.Local().Format(full))
	}
	if t.ResumeCount > 0 {
		value := fmt.Sprint(t.ResumeCount)
		if !t.ResumedAt.IsZero() {
			value += "  " + t.ResumedAt.Local().Format(full)
		}
		c.field("Resumed", value)
	}
	c.field("Session", t.SessionID)
	c.field("Window", t.WindowID)
}

func (c *console) taskAction(action string, t *state.Task) {
	title := display.TaskTitle(t)
	c.notice(terminal.Good, action, title)
	if t.ID != title {
		c.field("Task ID", t.ID)
	}
}

func (c *console) resumed(res layout.ResumeResult) {
	if res.AlreadyActive {
		c.taskAction("Focused", res.Task)
		c.field("Window", res.WindowID)
		return
	}
	mode := "New tab"
	if res.InPlace {
		mode = "Current tab"
	}
	title := display.TaskTitle(res.Task)
	c.heading(title, mode)
	for _, p := range res.Panes {
		outcome, code := "Fresh", terminal.Subtle
		if p.ResumedChat {
			outcome, code = "Resumed", terminal.Good
		} else if p.FallbackReason != "" {
			outcome, code = "Fresh", terminal.Warn
		}
		c.pair("  "+c.ink(terminal.Text, p.Alias), c.ink(terminal.Subtle, display.HarnessName(p.Harness)), c.ink(code, outcome))
		if p.ResumedChat {
			c.memberField("Chat", p.AgentSessionID)
		} else {
			c.memberField("Reason", p.FallbackReason)
		}
		c.memberField("Pane", p.BlockID)
	}
	c.field("Board", res.BoardBlockID)
	c.field("Window", res.WindowID)
	if res.Task.ID != title {
		c.field("Task ID", res.Task.ID)
	}
}
