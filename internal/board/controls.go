package board

import (
	"fmt"
	"strings"

	"github.com/smarticen/rex-ade/internal/display"
	"github.com/smarticen/rex-ade/internal/terminal"
)

// A member's state belongs on its own row. Only call for attention here
// when scrolling has put a blocked or failed member out of sight.
func (v *viewport) status(r RenderOptions, y int) string {
	message := r.alert(v.snapshot, v.notice)
	if v.limit == 0 || r.Width < 9 {
		return message
	}
	if message == "" && !v.busy && v.selected != "" {
		var failed, blocked int
		for _, m := range v.snapshot.Members {
			if v.visible(m.BlockID) {
				continue
			}
			switch memberState(m) {
			case display.Failed:
				failed++
			case display.Blocked:
				blocked++
			}
		}
		if failed > 0 {
			message = r.style(terminal.Bad, fmt.Sprintf("%d failed", failed))
		} else if blocked > 0 {
			message = r.style(terminal.Warn, fmt.Sprintf("%d blocked", blocked))
		}
	}
	line := terminal.PadRight(terminal.Truncate(message, r.Width-4), r.Width-4)
	for _, arrow := range []struct {
		icon   string
		action command
		active bool
	}{
		{"↑", pageUp, v.offset > 0}, {"↓", pageDown, v.offset < v.limit},
	} {
		line += " "
		glyph := " "
		if arrow.active {
			glyph = r.style(terminal.Accent, arrow.icon)
			x := terminal.Width(line) + 1
			v.hits = append(v.hits, target{arrow.action, "", y, x, x})
		}
		line += glyph
	}
	return line
}

type action struct {
	command
	key, label string
}

func (v *viewport) actions(r RenderOptions, y int) string {
	if r.Height < 5 {
		if alert := r.alert(v.snapshot, v.notice); alert != "" {
			return alert
		}
	}
	if v.busy {
		label := r.style(terminal.Muted, "Opening…")
		if r.Width >= 17 {
			v.hits = append(v.hits, v.target(quit, y, r.Width-5, r.Width))
			label = splitLine(label, r.style(terminal.Key, "q")+" Quit", r.Width)
		}
		return label
	}
	var actions []action
	if v.selectedVisible() {
		actions = append(actions, action{focus, "↵", "Focus"})
	}
	if v.canManage {
		actions = append(actions, action{manage, "m", "Explore"})
	}
	actions = append(actions, action{toggleMenu, "?", "Actions"})
	return v.buttons(r, y, actions...)
}

// Collapse trailing labels before hiding keys. Hit ranges are calculated
// from the displayed text, including the reduced labels in a narrow pane.
func (v *viewport) buttons(r RenderOptions, y int, actions ...action) string {
	room := r.Width
	for _, a := range actions {
		room -= terminal.Width(a.key)
	}
	spaces := len(actions) - 1
	if room < spaces {
		// A single cell still affords access to the full action list.
		v.hits = append(v.hits, v.target(toggleMenu, y, 1, 1))
		return r.style(terminal.Key, "?")
	}
	labels := 0
	for _, a := range actions {
		size := terminal.Width(a.label) + 1
		if room-size < spaces {
			break
		}
		room -= size
		labels++
	}
	gap := strings.Repeat(" ", min(3, room/max(1, spaces)))
	var line string
	for i, a := range actions {
		if i > 0 {
			line += gap
		}
		x := terminal.Width(line) + 1
		line += r.style(terminal.Key, a.key)
		if i < labels {
			line += " " + r.style(terminal.Subtle, a.label)
		}
		v.hits = append(v.hits, v.target(a.command, y, x, terminal.Width(line)))
	}
	return line
}

func (v *viewport) target(cmd command, y, x1, x2 int) target {
	var block string
	if cmd == focus {
		block = v.selected
	}
	return target{cmd, block, y, x1, x2}
}

// Rebuild the available actions from the current frame. A refresh or
// resize can remove a pane, a scroll target, or the entire focus command.
type actionMenu struct {
	items      []action
	index, top int
	origin     string
}

func (m *actionMenu) move(by int) {
	m.index = max(0, min(len(m.items)-1, m.index+by))
}

func (v *viewport) menuHeader(r RenderOptions) string {
	line := r.style(terminal.Bold, "Actions")
	if r.Width < 17 {
		return line
	}
	line = terminal.PadRight(line, r.Width-8)
	for _, nav := range []struct {
		cmd     command
		label   string
		enabled bool
	}{
		{moveUp, "k ↑", v.menu.index > 0}, {moveDown, "j ↓", v.menu.index+1 < len(v.menu.items)},
	} {
		if nav.cmd == moveDown {
			line += "  "
		}
		if !nav.enabled {
			line += r.style(terminal.Muted, nav.label)
			continue
		}
		x := terminal.Width(line) + 1
		line += r.style(terminal.Key, nav.label)
		v.hits = append(v.hits, v.target(nav.cmd, 1, x, terminal.Width(line)))
	}
	return line
}

func (v *viewport) menuLines(r RenderOptions) []string {
	m := v.menu
	if r.Width < 3 {
		// Never bind a command whose label would be completely invisible.
		v.hits = v.hits[:0]
		m.items = nil
		return []string{v.buttons(r, 1, action{toggleMenu, "Esc", "Back"})}
	}
	previous := none
	if len(m.items) > 0 {
		previous = m.items[m.index].command
	}
	m.items = m.items[:0]
	if member := v.member(v.selected); member != nil && v.selected == m.origin && v.selectedVisible() {
		m.items = append(m.items, action{focus, "", "Focus " + displayText(member.Alias)})
	}
	if v.canManage {
		m.items = append(m.items, action{manage, "m", "Task Explorer"})
	}
	if len(v.sections) > 1 {
		m.items = append(m.items, action{nextSection, "Tab", "Next section"}, action{previousSection, "⇧Tab", "Prev section"})
	}
	if v.offset > 0 {
		m.items = append(m.items, action{pageUp, "PgUp", "Page up"})
	}
	if v.offset < v.limit {
		m.items = append(m.items, action{pageDown, "PgDn", "Page down"})
	}
	m.index = 0
	if previous != none {
		// Fall back to Refresh if the highlighted command disappeared.
		m.index = len(m.items)
	}
	m.items = append(m.items, action{refresh, "r", "Refresh"}, action{quit, "q", "Quit"})
	for i, a := range m.items {
		if a.command == previous {
			m.index = i
		}
	}

	v.hits = v.hits[:0]
	r.Height = min(r.Height, len(m.items)+4)
	lines := make([]string, r.Height)
	top := 0
	if r.Height >= 4 {
		lines[0] = v.menuHeader(r)
		top++
	}
	if r.Height >= len(m.items)+4 {
		top++
	}
	page := max(r.Height-top-1, 1)
	m.top = min(m.top, m.index, len(m.items)-page)
	m.top = max(0, m.top, m.index-page+1)
	for i, a := range m.items[m.top:min(m.top+page, len(m.items))] {
		label := a.label
		if r.Width < 8 && a.key != "" {
			label = a.key
		} else if terminal.Width(a.key)+6 <= r.Width {
			label = splitLine(label, a.key, r.Width-2)
		}
		label = terminal.Truncate(label, r.Width-2)
		if i+m.top == m.index {
			lines[top+i] = r.selection(" " + label)
		} else {
			lines[top+i] = "  " + label
		}
		v.hits = append(v.hits, v.target(a.command, top+i+1, 1, r.Width))
	}
	if r.Height >= 2 {
		lines[r.Height-1] = v.buttons(r, r.Height, action{m.items[m.index].command, "↵", "Run"}, action{toggleMenu, "Esc", "Back"})
	}
	return lines
}
