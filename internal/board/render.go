package board

import (
	"cmp"
	"strings"

	"github.com/smarticen/rex-ade/internal/terminal"
)

// RenderOptions controls the common static and interactive layout.
type RenderOptions struct {
	Width, Height int
	Color         bool
	Sidebar       bool
}

// Only the painted member column is a focus target. A message next to a
// member in the wide layout must never activate that member.
type row struct {
	text, aside string
	block       string
	cells       int
	detail      bool
	section     bool
}

func (item row) line() string {
	if item.aside == "" {
		return item.text
	}
	return terminal.PadRight(terminal.Truncate(item.text, item.cells), item.cells) + item.aside
}

// Render is a plain snapshot, with no next-action controls or screen fill.
func Render(s Snapshot, r RenderOptions) string {
	if r.Width <= 0 {
		r.Width = 36
	}
	lines := r.header(s)
	room := r.Height - len(lines) - 1
	if r.Height <= 0 {
		room = 0
	} else if room <= 0 {
		if len(lines) < r.Height {
			lines = append(lines, r.source(s))
		}
		return r.frame(lines)
	}
	body := r.body(s, "", room)
	if room == 1 && len(s.Members) > 0 && len(body) > 1 {
		// Spend the only data row on a real member, not the section title.
		return r.frame(append(lines, body[1].line(), r.source(s)))
	}
	for i, item := range body {
		if room > 0 && (i >= room || item.section && item.aside == "" && i+1 == room && len(body) > room) {
			break
		}
		lines = append(lines, item.line())
	}
	return r.frame(append(lines, r.source(s)))
}

func (r RenderOptions) frame(lines []string) string {
	if r.Height > 0 && len(lines) > r.Height {
		lines = lines[:r.Height]
	}
	for i := range lines {
		lines[i] = terminal.Truncate(lines[i], r.Width)
	}
	return strings.Join(lines, "\n") + "\n"
}

func (r RenderOptions) style(code, text string) string {
	return terminal.Style(r.Color, code, text)
}

func displayText(s string) string { return strings.TrimSpace(terminal.Clean(s)) }

// Keep the right hand annotation intact when there is enough room for both.
func splitLine(left, right string, width int) string {
	rightW := terminal.Width(right)
	if rightW == 0 || rightW+2 > width {
		return terminal.Truncate(left, width)
	}
	return terminal.PadRight(terminal.Truncate(left, width-rightW-1), width-rightW) + right
}

func (r RenderOptions) header(s Snapshot) []string {
	project := displayText(s.ProjectName)
	title := cmp.Or(displayText(s.taskName), displayText(s.TaskSlug), project, "Workflow")
	if r.Width < 12 || r.Height > 0 && r.Height < 6 {
		return []string{r.style(terminal.Text+terminal.Bold, terminal.Truncate(title, r.Width))}
	}
	if strings.EqualFold(title, project) {
		project = ""
	}
	branch := ""
	if len(s.Repos) == 1 && s.Repos[0].Name == s.ProjectName {
		if name := displayText(s.Repos[0].Branch); name != "" {
			branch = "⎇ " + name
		}
	}
	withBranch := func(line string) string {
		if branch != "" && terminal.Width(line+branch)+3 <= r.Width {
			return splitLine(line, r.style(terminal.Muted, branch), r.Width)
		}
		return terminal.Truncate(line, r.Width)
	}
	name := r.style(terminal.Bold+terminal.Text, title)
	roomy := r.Height <= 0 || r.Height >= 14
	line := name
	if project != "" {
		parent := r.style(terminal.Muted, project+" / ")
		if terminal.Width(line+parent) <= r.Width {
			line = parent + name
		} else if roomy {
			// Match the member inset, letting long task names use every cell.
			if terminal.Width(name)+2 <= r.Width {
				name = "  " + name
			}
			return []string{withBranch(r.style(terminal.Muted, project)), terminal.Truncate(name, r.Width)}
		}
	}
	return []string{withBranch(line)}
}

func (r RenderOptions) alert(s Snapshot, notice string) string {
	switch {
	case notice != "":
		return r.style(terminal.Bad, "! "+displayText(notice))
	case s.StateError != "":
		return r.style(terminal.Bad, "! State unavailable")
	case s.Offline:
		return r.style(terminal.Warn, "! Rex offline")
	case s.TeamError != "" || s.TeamSource == "error":
		return r.style(terminal.Bad, "! Invalid team.md")
	}
	return ""
}

func (r RenderOptions) source(s Snapshot) string {
	if warning := r.alert(s, ""); warning != "" {
		return warning
	}
	team := "No team.md"
	if s.TeamSource == "team.md" {
		team = "team.md"
		if scope := displayText(s.TeamScope); scope != "" {
			team += " (" + scope + ")"
			if terminal.Width(team) > r.Width {
				team = scope + " team"
			}
		}
	}
	return r.style(terminal.Muted, team)
}

func (r RenderOptions) heading(title, meta string) row {
	if terminal.Width(title+meta)+2 > r.Width {
		meta = ""
	}
	return row{text: splitLine(r.style(terminal.Subtle, title), r.style(terminal.Muted, meta), r.Width), section: true}
}

// Body order follows the reading order: people and their messages, then
// routing and repositories. Wide screens keep people on the left.
func (r RenderOptions) body(s Snapshot, selected string, page int) []row {
	repos := len(s.Repos) > 1 || len(s.Repos) == 1 && s.Repos[0].Name != s.ProjectName
	messages, workflow := len(s.Recent) > 0, len(s.Workflow) > 0
	wide := !r.Sidebar && r.Width >= 68 && (messages || workflow || repos)
	left, right := r, r
	if wide {
		left.Width = min((r.Width-3)/2, 55)
		right.Width = r.Width - left.Width - 3
	}
	// Unbounded snapshots can show all detail. A sidebar should show the
	// roster and the newest message before spending rows on metadata.
	details := page <= 0 || page >= 2*len(s.Members)+6
	gaps := page <= 0 || page >= 11
	var first, second []row
	stack := func(dst *[]row, rows []row) {
		if len(rows) == 0 {
			return
		}
		if gaps && len(*dst) > 0 {
			*dst = append(*dst, row{})
		}
		*dst = append(*dst, rows...)
	}
	stack(&first, left.members(s, selected, details))
	if messages {
		stack(&second, right.messages(s, wide && gaps))
	}
	if workflow {
		if wide && messages {
			stack(&first, left.workflow(s, details))
		} else {
			stack(&second, right.workflow(s, details))
		}
	}
	if repos {
		stack(&second, right.repos(s))
	}
	if !wide {
		stack(&first, second)
		return compactGaps(first, page)
	}
	first, second = compactGaps(first, page), compactGaps(second, page)
	size := max(len(first), len(second))
	rows := make([]row, size)
	for i := range rows {
		if i < len(first) {
			rows[i] = first[i]
		}
		if i < len(second) {
			rows[i].section = rows[i].section || second[i].section
			if second[i].text != "" {
				rows[i].cells, rows[i].aside = left.Width, "   "+second[i].text
			}
		}
	}
	return rows
}

// Prefer the original spacing unless removing blank lines fits the whole page.
func compactGaps(rows []row, page int) []row {
	if page <= 0 || len(rows) <= page {
		return rows
	}
	count := 0
	for _, item := range rows {
		if item.text != "" {
			count++
		}
	}
	if count > page {
		return rows
	}
	keep := page - count
	out := rows[:0]
	for _, item := range rows {
		if item.text == "" {
			if keep == 0 {
				continue
			}
			keep--
		}
		out = append(out, item)
	}
	return out
}
