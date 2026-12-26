package board

import (
	"context"
	"errors"
	"strings"

	"github.com/smarticen/rex-ade/internal/display"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/terminal"
)

type command int

const (
	none command = iota
	focus
	manage
	quit
	refresh
	pageUp
	pageDown
	nextSection
	previousSection
	toggleMenu
	moveUp
	moveDown
)

type target struct {
	command   command
	block     string
	y, x1, x2 int
}

type viewport struct {
	snapshot            Snapshot
	canManage, canFocus bool
	loading, busy       bool
	notice              string
	selected            string
	reveal              bool
	offset, page, limit int
	sections            []int
	hits                []target
	menu                *actionMenu
}

func (v *viewport) show(s Snapshot) {
	v.snapshot, v.loading = s, false
	if v.selected != "" && v.member(v.selected) != nil {
		v.reveal = v.selectedVisible()
		return
	}
	v.selected = ""
	if !v.canFocus || s.Offline || s.StateError != "" {
		return
	}
	// Prioritize a request for attention on first load only. Keep the
	// original member order and never move an existing selection on refresh.
	best := -1
	for _, m := range s.Members {
		if !m.Active || m.BlockID == "" || displayText(m.Alias) == "" {
			continue
		}
		priority := 0
		switch memberState(m) {
		case display.Failed:
			priority = 3
		case display.Blocked:
			priority = 2
		default:
			if m.Pending > 0 {
				priority = 1
			}
		}
		if priority > best {
			v.selected, best = m.BlockID, priority
		}
	}
	v.reveal = v.selected != ""
}

func (v *viewport) member(block string) *MemberStatus {
	if v.canFocus && !v.snapshot.Offline && v.snapshot.StateError == "" && block != "" {
		for i, m := range v.snapshot.Members {
			if m.Active && m.BlockID == block && displayText(m.Alias) != "" {
				return &v.snapshot.Members[i]
			}
		}
	}
	return nil
}

func (v *viewport) move(delta int) {
	if !v.canFocus || v.snapshot.Offline || v.snapshot.StateError != "" {
		return
	}
	members := v.snapshot.Members
	start := -1
	if delta < 0 {
		start = len(members)
	}
	for i, m := range members {
		if v.selected != "" && m.BlockID == v.selected {
			start = i
			break
		}
	}
	for i := start + delta; i >= 0 && i < len(members); i += delta {
		m := members[i]
		if m.Active && m.BlockID != "" && displayText(m.Alias) != "" {
			v.selected = m.BlockID
			break
		}
	}
	v.reveal = true
}

func (v *viewport) scroll(delta int) {
	v.offset += delta
	if v.offset < 0 {
		v.offset = 0
	}
	if v.offset > v.limit {
		v.offset = v.limit
	}
	v.reveal = false
}

func (v *viewport) visible(block string) bool {
	for _, hit := range v.hits {
		if hit.command == focus && hit.block == block {
			return true
		}
	}
	return false
}

func (v *viewport) selectedVisible() bool { return v.visible(v.selected) }

func (v *viewport) draw(r RenderOptions) string {
	v.hits = v.hits[:0]
	if r.Width <= 0 || r.Height <= 0 {
		return ""
	}
	if v.loading {
		lines := make([]string, r.Height)
		lines[0] = r.style(terminal.Muted, "Loading…")
		return r.canvas(lines)
	}
	// Collapse margins on an actual sidebar. In a full terminal use the
	// same inset for painting and hit testing as the task manager.
	x, y := 0, 0
	switch {
	case r.Width >= 110:
		x = max(3, (r.Width-158)/2)
	case r.Width >= 64:
		x = 2
	case r.Width >= 30:
		x = 1
	}
	if r.Height >= 18 && x > 0 {
		y = 1
	}
	lines := make([]string, r.Height)
	inner := RenderOptions{Width: r.Width - 2*x, Height: r.Height - 2*y, Color: r.Color}
	content := v.layout(inner)
	if v.menu != nil {
		panelWidth := min(48, inner.Width)
		x += (inner.Width - panelWidth) / 2
		inner.Width = panelWidth
		content = v.menuLines(inner)
		y += (inner.Height - len(content)) / 3
	}
	for i, line := range content {
		lines[i+y] = strings.Repeat(" ", x) + line
	}
	for i := range v.hits {
		v.hits[i].x1 += x
		v.hits[i].x2 += x
		v.hits[i].y += y
	}
	return r.canvas(lines)
}

func (v *viewport) layout(r RenderOptions) []string {
	s := v.snapshot
	lines := r.header(s)
	if r.Height < 4 {
		lines = nil
	} else if r.Height >= 15 {
		lines = append(lines, "")
	}
	footer := 0
	if r.Height >= 2 {
		footer++
	}
	v.page = r.Height - len(lines) - footer
	body := r.body(s, v.selected, v.page)
	if r.Height >= 5 && (len(body) > v.page || r.alert(s, v.notice) != "") {
		footer++
		v.page--
	}
	v.limit = max(len(body)-v.page, 0)
	v.sections = v.sections[:0]
	for i, item := range body {
		if !item.section {
			continue
		}
		pos := min(i, v.limit)
		if len(v.sections) == 0 || v.sections[len(v.sections)-1] != pos {
			v.sections = append(v.sections, pos)
		}
	}
	if v.reveal {
		for i, line := range body {
			if v.selected != "" && line.block == v.selected && !line.detail {
				if i < v.offset {
					v.offset = i
				} else if i >= v.offset+v.page {
					v.offset = i - v.page + 1
				}
				break
			}
		}
	}
	v.scroll(0)
	for i := 0; i < v.page; i++ {
		var line row
		if v.offset+i < len(body) {
			line = body[v.offset+i]
		}
		// Never show a target on an orphaned detail line. The right
		// column may still carry an independent message on the same row.
		if line.detail && i == 0 {
			line.text, line.block = "", ""
		}
		if line.section && line.aside == "" && i == v.page-1 && v.page > 1 && v.offset+i+1 < len(body) {
			line.text = ""
		}
		lines = append(lines, line.line())
		if line.block != "" && !v.busy && v.selected != "" {
			v.hits = append(v.hits, target{focus, line.block, len(lines), 1, line.cells})
		}
	}
	if footer > 1 {
		lines = append(lines, v.status(r, len(lines)+1))
	}
	if footer > 0 {
		lines = append(lines, v.actions(r, len(lines)+1))
	}
	return lines
}

func (r RenderOptions) canvas(lines []string) string {
	for i := range lines {
		lines[i] = terminal.Band(r.Color, terminal.Canvas+terminal.Text, lines[i], r.Width)
	}
	return r.frame(lines)
}

func (v *viewport) jump(next bool) {
	offset := 0
	for _, pos := range v.sections {
		if next && pos > v.offset {
			offset = pos
			break
		}
		if !next && (v.offset == 0 || pos < v.offset) {
			offset = pos
		}
	}
	v.scroll(offset - v.offset)
}

func (v *viewport) input(e terminal.Event) command {
	var cmd command
	switch e.Kind {
	case terminal.EventMouse:
		switch e.Mouse {
		case terminal.MouseWheelUp, terminal.MouseWheelDown:
			by := 1
			if e.Mouse == terminal.MouseWheelUp {
				by = -1
			}
			if v.menu != nil {
				v.menu.move(by)
			} else {
				v.scroll(3 * by)
			}
		case terminal.MouseLeftPress:
			for _, hit := range v.hits {
				if e.MouseY == hit.y && e.MouseX >= hit.x1 && e.MouseX <= hit.x2 {
					cmd = hit.command
					if cmd == focus {
						v.selected = hit.block
					}
					break
				}
			}
		}
	case terminal.EventResize:
		v.reveal = v.selectedVisible()
	case terminal.EventKey:
		switch e.Key {
		case terminal.KeyEsc:
			if v.menu != nil {
				cmd = toggleMenu
			} else {
				return quit
			}
		case terminal.KeyCtrlC, terminal.KeyCtrlD:
			return quit
		case terminal.KeyCtrlR:
			cmd = refresh
		case terminal.KeyEnter:
			if v.menu != nil && len(v.menu.items) > 0 {
				cmd = v.menu.items[v.menu.index].command
			} else if v.selectedVisible() {
				cmd = focus
			}
		case terminal.KeyUp:
			cmd = moveUp
		case terminal.KeyDown:
			cmd = moveDown
		case terminal.KeyHome:
			if v.menu != nil {
				v.menu.move(-len(v.menu.items))
			} else {
				v.scroll(-v.limit)
			}
		case terminal.KeyEnd:
			if v.menu != nil {
				v.menu.move(len(v.menu.items))
			} else {
				v.scroll(v.limit)
			}
		case terminal.KeyTab:
			cmd = nextSection
		case terminal.KeyShiftTab:
			cmd = previousSection
		case terminal.KeyPgUp:
			cmd = pageUp
		case terminal.KeyPgDn:
			cmd = pageDown
		case terminal.KeyRune:
			switch e.Rune {
			case 'j':
				cmd = moveDown
			case 'k':
				cmd = moveUp
			case '?':
				cmd = toggleMenu
			case 'm':
				if v.canManage {
					cmd = manage
				}
			case 'r':
				cmd = refresh
			case 'q':
				return quit
			}
		}
	}
	if cmd == none || v.busy && (cmd == focus || cmd == manage || cmd == toggleMenu) {
		return none
	}
	if cmd == moveUp || cmd == moveDown {
		delta := 1
		if cmd == moveUp {
			delta = -1
		}
		if v.menu != nil {
			v.menu.move(delta)
		} else if !v.busy {
			v.move(delta)
		}
		return none
	}
	if cmd == toggleMenu && v.menu == nil {
		if !v.loading {
			v.menu = &actionMenu{origin: v.selected}
		}
		return none
	}
	v.menu = nil
	switch cmd {
	case toggleMenu:
		return none
	case nextSection, previousSection:
		v.jump(cmd == nextSection)
		return none
	case pageUp:
		v.scroll(-v.page)
		return none
	case pageDown:
		v.scroll(v.page)
		return none
	}
	return cmd
}

func focusMember(ctx context.Context, opts CollectOptions, member MemberStatus) error {
	changed := errors.New("Pane changed")
	if opts.Client == nil || !member.Active || member.BlockID == "" || opts.SessionID == "" || opts.WindowID == "" {
		return changed
	}
	// Re-read the binding after inspecting Rex. No state lock spans a CLI call.
	block, err := rex.Inspect(opts.Client, member.BlockID)
	if err != nil || block.SessionID != opts.SessionID || block.WindowID != opts.WindowID || block.ID != member.BlockID {
		return changed
	}
	reg, err := state.Snapshot(opts.Paths.StateDir)
	if err != nil {
		return errors.New("State unavailable")
	}
	a := reg.Agents[member.BlockID]
	if !a.Matches(block) || a.Alias != member.Alias || a.TaskKey() != member.taskID || a.PaneToken != member.paneToken {
		return changed
	}
	task := reg.FindTaskByWindow(opts.SessionID, opts.WindowID)
	if task == nil && member.ownerID != "" || task != nil && task.ID != member.ownerID || !currentMember(task, a) {
		return changed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return opts.Client.FocusBlock(opts.SessionID, member.BlockID)
}
