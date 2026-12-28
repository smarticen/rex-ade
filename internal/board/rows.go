package board

import (
	"fmt"
	"slices"
	"strings"

	"github.com/smarticen/rex-ade/internal/display"
	"github.com/smarticen/rex-ade/internal/terminal"
)

func memberState(m MemberStatus) display.Activity {
	if !m.Active {
		if m.BlockID != "" {
			return display.Offline
		}
		return display.Standby
	}
	return display.MemberActivity(m.RexStatus, m.Phase)
}

func (r RenderOptions) members(s Snapshot, selected string, details bool) []row {
	if len(s.Members) == 0 {
		return []row{{text: r.style(terminal.Muted, "No active panes"), section: true}}
	}
	count := fmt.Sprintf("%d active", s.ActiveCount)
	if s.TotalCount > s.ActiveCount {
		count = fmt.Sprintf("%d/%d active", s.ActiveCount, s.TotalCount)
	}
	if s.Offline || s.StateError != "" {
		count = ""
	}
	rows := []row{r.heading("Members", count)}
	for _, m := range s.Members {
		rows = append(rows, r.member(m, selected, details)...)
	}
	return rows
}

// Give the selected row one foreground. Keep a cursor in monochrome so
// the same member remains identifiable when highlighting is unavailable.
func (r RenderOptions) selection(text string) string {
	return r.style(terminal.Selected, terminal.PadRight(terminal.Clip("›"+text, r.Width), r.Width))
}

// A blocked member takes priority over a repeated mail count.
func (r RenderOptions) member(m MemberStatus, selected string, details bool) []row {
	alias := displayText(m.Alias)
	block := ""
	if m.Active && alias != "" && r.Width >= 5 {
		block = m.BlockID
	}
	focused := block != "" && selected == block
	pad := min(2, max(0, r.Width-3))
	if r.Width < 16 {
		pad = min(pad, 1)
	}
	plain := r
	plain.Color = r.Color && !focused
	prefix := strings.Repeat(" ", pad)
	tone := terminal.Text
	if focused {
		prefix = prefix[1:]
	} else if !m.Active {
		tone = terminal.Muted
	}
	state := memberState(m)
	pending := ""
	if m.Pending > 0 && m.Active {
		pending = plain.style(terminal.Subtle, fmt.Sprintf("✉%d", m.Pending)) + " "
	}
	critical := state == display.Failed || state == display.Blocked
	if critical && pad+terminal.Width(alias+pending+state.Label)+1 > r.Width {
		pending = ""
	}
	labelTone := terminal.Muted
	if critical {
		labelTone = state.Tone
	}
	glyph, label := plain.style(state.Tone, state.Glyph), plain.style(labelTone, state.Label)
	right := ""
	for _, status := range []string{glyph + " " + label, label, glyph} {
		right = pending + status
		room := r.Width - pad - terminal.Width(right) - 1
		if terminal.Width(alias) <= room || critical && status == label && room >= 8 {
			break
		}
	}
	if pad+terminal.Width(right)+4 > r.Width {
		right = glyph
	}
	if pad+terminal.Width(right)+5 > r.Width {
		right = ""
	}
	available := r.Width - pad
	if right != "" {
		available -= terminal.Width(right) + 1
	}
	name := plain.style(tone, terminal.Truncate(alias, available))
	tags := r.memberTags(m)
	inline, rest := fitTags(tags, available-terminal.Width(alias)-3)
	if inline != "" {
		name += plain.style(terminal.Muted, "  "+inline)
	}
	width := r.Width
	if focused {
		width--
	}
	line := splitLine(prefix+name, right, width)
	if focused {
		line = r.selection(line)
	}
	rows := []row{{text: line, block: block, cells: r.Width}}
	// Keep the roster compact. Selection reveals the remaining context;
	// plain snapshots have no selection so include every member's tags.
	if details && len(rest) > 0 && r.Width >= 12 && (selected == "" || focused) {
		meta, _ := fitTags(rest, r.Width-pad)
		if meta == "" {
			meta = terminal.Truncate(rest[0], r.Width-pad)
		}
		rows = append(rows, row{text: strings.Repeat(" ", pad) + r.style(terminal.Muted, meta), block: block, cells: r.Width, detail: true})
	}
	return rows
}

func (r RenderOptions) memberTags(m MemberStatus) []string {
	var tags []string
	add := func(value string) {
		item := displayText(value)
		if item == "" || strings.EqualFold(strings.TrimPrefix(m.Alias, "@"), item) {
			return
		}
		for _, known := range tags {
			if strings.EqualFold(item, known) {
				return
			}
		}
		tags = append(tags, item)
	}
	if m.Lead {
		add("Lead")
	}
	if m.Readonly {
		add("Read-only")
	} else if m.ReviewOnly {
		add("Review only")
	}
	add(display.HarnessName(m.Harness))
	if m.Repo != "." {
		add(m.Repo)
	}
	if !r.Sidebar {
		add(m.Role)
	}
	return tags
}

// A tag either fits in full or moves to the next line.
func fitTags(tags []string, width int) (string, []string) {
	for i, tag := range tags {
		width -= terminal.Width(tag)
		if width < 0 {
			return strings.Join(tags[:i], " · "), tags[i:]
		}
		width -= 3
	}
	return strings.Join(tags, " · "), nil
}

func (r RenderOptions) messages(s Snapshot, gaps bool) []row {
	rows := []row{r.heading("Messages", "")}
	for _, m := range slices.Backward(s.Recent) {
		if gaps && len(rows) > 1 {
			rows = append(rows, row{})
		}
		tag := ""
		switch m.Status {
		case "queued":
			tag = r.style(terminal.Warn, "Queued")
		case "uncertain":
			tag = r.style(terminal.Warn, "Uncertain")
		case "failed":
			tag = r.style(terminal.Bad, "Failed")
		case "cancelled":
			tag = r.style(terminal.Muted, "Cancelled")
		}
		where := route(m.From, m.To, false, r.Width-2)
		if tag == "" && !m.CreatedAt.IsZero() && terminal.Width(where)+9 <= r.Width {
			tag = r.style(terminal.Muted, m.CreatedAt.Local().Format("15:04"))
		}
		body := displayText(m.Body)
		if tag != "" && terminal.Width(where+tag)+3 > r.Width {
			budget := r.Width - terminal.Width(tag) - 3
			if budget >= 9 && terminal.Width(tag+body)+4 > r.Width {
				where = route(m.From, m.To, false, budget)
			} else {
				body = tag + "  " + body
				tag = ""
			}
		}
		rows = append(rows, row{text: splitLine(r.style(terminal.Muted, "  "+where), tag, r.Width)})
		if body != "" {
			rows = append(rows, row{text: "  " + terminal.Truncate(body, r.Width-2)})
		}
	}
	return rows
}

func (r RenderOptions) workflow(s Snapshot, details bool) []row {
	mode := ""
	if s.WorkflowInferred {
		mode = "Auto"
	}
	rows := []row{r.heading("Workflow", mode)}
	for _, edge := range s.Workflow {
		prefix, tone := "  ", terminal.Subtle
		if edge.Recent && edge.Active {
			prefix = r.style(terminal.Good, "• ")
		} else if !edge.Active {
			tone = terminal.Muted
		}
		line := prefix + r.style(tone, route(edge.From, edge.To, edge.Bidirectional, r.Width-2))
		label := ""
		if !r.Sidebar {
			label = displayText(edge.Label)
		}
		if label != "" && terminal.Width(line+label)+2 <= r.Width {
			line = splitLine(line, r.style(terminal.Muted, label), r.Width)
			label = ""
		}
		rows = append(rows, row{text: line})
		if label != "" && details {
			rows = append(rows, row{text: r.style(terminal.Muted, "    "+terminal.Truncate(label, r.Width-4))})
		}
	}
	return rows
}

func (r RenderOptions) repos(s Snapshot) []row {
	rows := []row{r.heading("Repositories", "")}
	for _, repo := range s.Repos {
		name := "  " + displayText(repo.Name)
		branch := terminal.Tail(displayText(repo.Branch), r.Width/2)
		roles := displayText(strings.Join(repo.ActiveRoles, ", "))
		if roles != "" && terminal.Width(name+roles+branch)+4 <= r.Width {
			name += r.style(terminal.Muted, "  "+roles)
			roles = ""
		}
		rows = append(rows, row{text: splitLine(name, r.style(terminal.Muted, branch), r.Width)})
		if roles != "" {
			rows = append(rows, row{text: r.style(terminal.Muted, "    "+roles)})
		}
	}
	return rows
}

// Allocate space jointly so a long sender cannot hide the destination.
func route(from, to string, both bool, width int) string {
	endpoint := func(name string) string {
		name = terminal.Clean(name)
		if name == "" || name == "user" || name == "all" || strings.HasPrefix(name, "@") {
			return name
		}
		return "@" + name
	}
	from, to = endpoint(from), endpoint(to)
	arrow := " → "
	if both {
		arrow = " ↔ "
	}
	if terminal.Width(from+arrow+to) > width {
		arrow = strings.TrimSpace(arrow)
	}
	if terminal.Width(from+arrow+to) > width {
		from, to = strings.TrimPrefix(from, "@"), strings.TrimPrefix(to, "@")
	}
	budget := width - terminal.Width(arrow)
	left := budget / 2
	if n := terminal.Width(from); n < left {
		left = n
	} else if n = terminal.Width(to); n < budget-left {
		left = budget - n
	}
	return terminal.Truncate(from, left) + arrow + terminal.Truncate(to, budget-left)
}
