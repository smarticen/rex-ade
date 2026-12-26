package tui

import (
	"fmt"
	"strings"

	"github.com/smarticen/rex-ade/internal/display"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/terminal"
)

// Footer priority follows the selected object. Rare and destructive commands
// are always available from Actions and by their direct keys.
func (f *frame) footer(y int) {
	actions := f.actions()
	space := f.w - 2*f.margin()
	f.align(y, f.margin())
	if f.mode == modeSearch || len(actions) == 1 {
		f.buttons(y, space, actions)
	} else {
		var row []command
		if actions[0].key == "↵" {
			row = append(row, actions[0])
		}
		if !f.details {
			if f.selectedTask() != nil {
				row = append(row, command{"details", "→", "Details"})
			} else if len(f.current().group.matched) > 0 {
				row = append(row, command{"tasks", "→", "Tasks"})
			}
		}
		for _, action := range actions {
			if action.name == "new" {
				row = append(row, action)
			}
		}
		row = append(row, command{"more", "?", "Actions"})
		f.buttons(y, space, row)
	}
	room := f.w - f.margin() - terminal.Width(f.lines[y])
	if f.offline && room >= 10 {
		f.align(y, f.w-f.margin()-7)
		f.write(y, terminal.Warn, "Offline")
	} else if f.refreshing && room >= 13 {
		f.align(y, f.w-f.margin()-10)
		f.write(y, terminal.Muted, "Refreshing")
	}
}

func (f *frame) addButton(box rect, name string) {
	if box.x2 < box.x1 {
		return
	}
	hit := hitButton{box, name}
	switch {
	case name == "details" || name == "tasks" || name == "back" || name == "fold-all":
		f.auxHits = append(f.auxHits, hit)
	default:
		f.buttonHits = append(f.buttonHits, hit)
	}
}

func (f *frame) buttonText(a command) string {
	if a.name == "confirm" {
		return f.style(terminal.Bad+terminal.Bold, a.key+" "+a.label)
	}
	return f.style(terminal.Key, a.key) + f.style(terminal.Subtle, " "+a.label)
}

// Drop entire labels when there is no space. Preserve a shortcut to the
// action list even when every secondary command has collapsed.
func (f *frame) buttons(y, width int, items []command) {
	end := terminal.Width(f.lines[y]) + width
	gap := 1
	if width >= 44 {
		gap = 3
	}
	if width >= 86 {
		gap = 4
	}
	pendingMenu := false
	for _, a := range items {
		if a.name == "more" {
			pendingMenu = true
		}
	}
	for i, a := range items {
		if a.name == "more" {
			pendingMenu = false
		}
		prefix := 0
		if terminal.Width(f.lines[y]) > end-width {
			prefix = gap
		}
		room := end - terminal.Width(f.lines[y]) - prefix
		if pendingMenu && i != 0 {
			room -= gap + 1
		}
		if room <= 0 {
			continue
		}
		label := f.buttonText(a)
		if terminal.Width(label) > room {
			if i != 0 && a.name != "more" && a.name != "cancel" {
				continue
			}
			label = f.style(terminal.Key, a.key)
			if terminal.Width(label) > room {
				continue
			}
		}
		f.write(y, "", strings.Repeat(" ", prefix))
		f.addButton(f.write(y, "", label), a.name)
	}
}

// Dialog bounds are independent of the list. Nothing behind a dialog is
// interactive, even on a one-row terminal.
type dialog struct{ x, y, w, h int }

func (f *frame) dialog(width, height int) dialog {
	w, h := min(width, f.w), min(height, f.h)
	d := dialog{(f.w - w) / 2, (f.h - h) / 2, w, h}
	if h >= 6 {
		d.y++
		d.h -= 2
	}
	if w >= 24 {
		d.x += 2
		d.w -= 4
	}
	return d
}

func (f *frame) finishDialog(d dialog) {
	left, top, width, height := d.x, d.y, d.w, d.h
	if left >= 2 {
		left -= 2
		width += 4
	}
	if top >= 1 {
		top--
		height += 2
	}
	for y := top; y < top+height; y++ {
		line := strings.TrimPrefix(f.lines[y], strings.Repeat(" ", left))
		f.lines[y] = strings.Repeat(" ", left) + terminal.Band(f.color, terminal.Surface+terminal.Text, line, width)
	}
}

// Outside the tree the time column is gone. Keep the distinguishing
// suffix visible even when a long task title needs to be clipped.
func (f *frame) taskSubject(t *state.Task, width int) string {
	title := f.titles[t]
	var suffix string
	if tag := f.tags[t]; tag != "" {
		suffix = "  " + tag
	}
	if display.AutomaticName(t) {
		room := width - terminal.Width(suffix) - 5
		if room >= 5 {
			if stamp := display.CompactStamp(t, room); stamp != "" {
				suffix = "  " + stamp + suffix
			}
		}
	}
	if room := width - terminal.Width(suffix); room > 0 {
		return terminal.Truncate(title, room) + suffix
	}
	return terminal.Truncate(title, width)
}

func (f *frame) subject(width int) string {
	if p := f.selectedProjectRec(); p != nil {
		return f.projectLabel(p.Root, p.Key, width)
	}
	title := f.taskSubject(f.selectedTask(), width)
	// A dialog replaces the tree. Keep the parent visible whenever the
	// complete task still fits alongside a useful directory name.
	if room := width - terminal.Width(title) - 3; room >= 4 {
		rec := f.current().group.Project
		if project := f.projectLabel(rec.Root, rec.Key, room); project != "" && project != title {
			title = project + " / " + title
		}
	}
	return terminal.Truncate(title, width)
}

// A right-aligned shortcut stays in the same hit target as its label.
// In monochrome the cursor still distinguishes selection from a checkmark.
func (f *frame) menuRow(y, width int, label, key, code string, selected bool) rect {
	if width < 12 {
		key = ""
	} else {
		key += " "
	}
	mark := "  "
	if selected {
		mark = "› "
	}
	room := width - terminal.Width(key)
	left := terminal.PadRight(terminal.Truncate(mark+label, room), room)
	if selected {
		return f.write(y, terminal.Selected, left+key)
	}
	return f.write(y, "", f.style(code, left)+f.style(terminal.Muted, key))
}

func (f *frame) menu() {
	actions := f.menuActions()
	d := f.dialog(54, len(actions)+6)
	y, rows := d.y, d.h
	if rows >= 3 {
		f.align(y, d.x)
		title := "Actions"
		f.write(y, terminal.Bold+terminal.Text, terminal.Truncate(title, d.w))
		if d.w >= 18 {
			f.write(y, terminal.Muted, "   "+f.subject(d.w-len(title)-3))
		}
		y++
		rows--
	}
	if rows >= 2 {
		rows--
		cy := y + rows
		f.align(cy, d.x)
		f.addButton(f.write(cy, terminal.Subtle, terminal.Clip("Esc Back", d.w)), "cancel")
	}
	if rows >= len(actions)+2 {
		y++
		rows -= 2
	}
	start := max(0, f.menuIndex-rows+1)
	for i := start; i < len(actions) && i < start+rows; i++ {
		a := actions[i]
		f.align(y, d.x)
		label := a.label
		if d.w >= 19 {
			switch a.name {
			case "resume":
				label = display.ResumeTask
				if a.label == "Focus" {
					label = display.FocusTab
				}
			case "open":
				label = display.OpenProject
			case "rename":
				label = display.RenameTask
			case "fresh":
				label = "New Chats"
				if d.w >= 25 {
					label = display.FreshTask
				}
			case "archive":
				label = "Archive Task"
			case "delete":
				label = "Delete Task…"
			case "forget":
				label = "Forget Project…"
			}
		}
		code := terminal.Text
		if a.name == "delete" || a.name == "forget" {
			code = terminal.Bad
		}
		box := f.menuRow(y, d.w, label, a.key, code, i == f.menuIndex)
		if box.x1 <= box.x2 {
			f.buttonHits = append(f.buttonHits, hitButton{box, a.name})
		}
		y++
	}
	f.finishDialog(d)
}

func (f *frame) nameDialog() {
	d := f.dialog(62, 7)
	y := d.y
	if d.h >= 3 {
		f.align(y, d.x)
		title := "Rename Task"
		if f.mode == modeNewTask {
			title = "New Task"
		}
		f.write(y, terminal.Bold, terminal.Truncate(title, d.w))
		if d.w >= len(title)+8 {
			f.write(y, terminal.Muted, "   "+f.subject(d.w-len(title)-3))
		}
		y++
		if d.h >= 5 {
			y++
		}
	}
	f.align(y, d.x)
	f.editorLine(y, d.w)
	if d.h >= 2 {
		y = d.y + d.h - 1
		f.align(y, d.x)
		f.buttons(y, d.w, f.actions())
	}
	f.finishDialog(d)
}

func (f *frame) confirmation() {
	verb, detail := "Delete task", ""
	if p := f.selectedProjectRec(); f.mode == modeConfirmForget && p != nil {
		verb, detail = "Forget project", terminal.Clean(p.Root)
	} else if t := f.selectedTask(); t != nil {
		detail = terminal.Clean(t.ID)
	}
	d := f.dialog(64, 7)
	f.align(d.y, d.x)
	if d.w < terminal.Width(verb)+7 {
		verb, _, _ = strings.Cut(verb, " ")
	}
	name := f.subject(d.w - terminal.Width(verb) - 4)
	f.write(d.y, terminal.Text+terminal.Bold, terminal.Truncate(verb+" \""+name+"\"?", d.w))
	if d.h >= 3 {
		f.align(d.y+1, d.x)
		f.write(d.y+1, terminal.Muted, terminal.Tail(detail, d.w))
	}
	// A repeated press at the position of Delete or Forget must never
	// accept the prompt. On tiny screens leave only keyboard confirmation.
	y := d.y + d.h - 1
	if y >= f.h-1 {
		y--
	}
	if y == f.trigger.y1-1 {
		y--
	}
	if y > d.y && (d.h < 3 || y > d.y+1) {
		f.align(y, d.x)
		f.buttons(y, d.w, f.actions())
	}
	f.finishDialog(d)
}

var scopeNames = [scopeCount]string{"Closed", "This folder", "All tasks", "Active"}
var shortScopes = [scopeCount]string{"Closed", "Here", "All", "Active"}

func (f *frame) scopeMenu() {
	d := f.dialog(38, int(scopeCount)+6)
	y, rows := d.y, d.h
	if rows >= 3 {
		f.align(y, d.x)
		f.write(y, terminal.Bold, "Filter")
		rows--
		y++
	}
	if rows >= 2 {
		rows--
		f.align(y+rows, d.x)
		f.addButton(f.write(y+rows, terminal.Subtle, terminal.Clip("Esc Back", d.w)), "cancel")
	}
	if rows >= int(scopeCount)+2 {
		y++
		rows -= 2
	}
	start := min(max(0, f.menuIndex-rows+1), max(0, int(scopeCount)-rows))
	for i := start; i < min(int(scopeCount), start+rows); i++ {
		f.align(y, d.x)
		name := scopeNames[i]
		if d.w >= 25 {
			name += fmt.Sprintf(" (%d)", f.scopeCounts[i])
		} else if d.w < 18 {
			name = shortScopes[i]
		}
		if f.scope == Scope(i) {
			name += " ✓"
		}
		box := f.menuRow(y, d.w, name, fmt.Sprint(i+1), terminal.Text, i == f.menuIndex)
		if box.x1 <= box.x2 {
			f.scopeHits = append(f.scopeHits, hitScope{box, Scope(i)})
		}
		y++
	}
	f.finishDialog(d)
}
