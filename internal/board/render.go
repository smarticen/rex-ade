package board

import (
	"fmt"
	"strings"
	"unicode"
)

// RenderOptions controls board dimensions and ANSI coloring.
type RenderOptions struct {
	Width  int
	Height int
	Color  bool
}

const (
	ansiReset  = "\x1b[0m"
	ansiBold   = "\x1b[1m"
	ansiDim    = "\x1b[2m"
	ansiRed    = "\x1b[31m"
	ansiGreen  = "\x1b[32m"
	ansiYellow = "\x1b[33m"
	ansiCyan   = "\x1b[36m"
)

type palette struct {
	color bool
}

func (p palette) wrap(code, s string) string {
	if !p.color || s == "" {
		return s
	}
	return code + s + ansiReset
}

func (p palette) bold(s string) string   { return p.wrap(ansiBold, s) }
func (p palette) dim(s string) string    { return p.wrap(ansiDim, s) }
func (p palette) red(s string) string    { return p.wrap(ansiRed, s) }
func (p palette) green(s string) string  { return p.wrap(ansiGreen, s) }
func (p palette) yellow(s string) string { return p.wrap(ansiYellow, s) }
func (p palette) cyan(s string) string   { return p.wrap(ansiCyan, s) }

// Render formats snap into a narrow terminal dashboard guaranteed to fit Width and Height.
func Render(snap Snapshot, opts RenderOptions) string {
	width := opts.Width
	if width <= 0 {
		width = 36
	}
	if width < 20 {
		width = 20
	}
	height := opts.Height
	pal := palette{color: opts.Color}

	// Build each logical section separately so we can gracefully trim optional
	// detail lines if height is constrained while preserving key sections and footer.
	headerLines := buildHeader(snap, width, pal)
	repoLines := buildRepos(snap, width, pal)
	compactHeight := height > 0 && height < 26
	memberLines := buildMembers(snap, width, pal, !compactHeight)
	workflowLines := buildWorkflow(snap, width, pal, !compactHeight)
	activityLines := buildActivity(snap, width, pal)
	footerLine := buildFooter(snap, width, pal)

	var body []string
	body = append(body, headerLines...)
	body = append(body, "")
	body = append(body, repoLines...)
	body = append(body, "")
	body = append(body, memberLines...)
	body = append(body, "")
	body = append(body, workflowLines...)

	if height > 0 {
		// Reserve 1 line for footer.
		maxBody := height - 1
		if maxBody < 1 {
			maxBody = 1
		}
		if len(activityLines) > 0 && len(body)+1+len(activityLines) <= maxBody {
			body = append(body, "")
			body = append(body, activityLines...)
		} else if len(activityLines) > 0 && len(body)+2 <= maxBody {
			// Fit header + as many recent activity lines as space allows.
			avail := maxBody - len(body) - 1
			if avail >= 2 {
				body = append(body, "")
				body = append(body, activityLines[0])
				tail := activityLines[1:]
				keep := avail - 1
				if keep < len(tail) {
					tail = tail[len(tail)-keep:]
				}
				body = append(body, tail...)
			}
		}
		if len(body) > maxBody {
			// Drop subtitles first if still over height.
			memberLines = buildMembers(snap, width, pal, false)
			workflowLines = buildWorkflow(snap, width, pal, false)
			body = nil
			body = append(body, headerLines...)
			body = append(body, repoLines...)
			body = append(body, memberLines...)
			body = append(body, workflowLines...)
			if len(body) > maxBody {
				body = body[:maxBody]
			}
		}
	} else if len(activityLines) > 0 {
		body = append(body, "")
		body = append(body, activityLines...)
	}

	out := append(body, footerLine)
	for i, line := range out {
		if displayWidth(stripANSI(line)) > width {
			out[i] = truncatePlainOrStyled(line, width)
		}
	}
	return strings.Join(out, "\n") + "\n"
}

func buildHeader(snap Snapshot, width int, pal palette) []string {
	inner := width - 2
	title := " REX-ADE "
	dashCount := inner - 1 - displayWidth(title)
	if dashCount < 0 {
		title = truncateWidth("REX-ADE", inner)
		dashCount = inner - displayWidth(title)
		top := "╭" + title + strings.Repeat("─", dashCount) + "╮"
		return []string{pal.cyan(top)}
	}
	top := "╭─" + title + strings.Repeat("─", dashCount) + "╮"
	projText := " " + snap.ProjectName
	projText = padRightWidth(truncateWidth(projText, inner), inner)
	lines := []string{
		pal.cyan(top),
		pal.cyan("│") + pal.bold(projText) + pal.cyan("│"),
	}
	if snap.TaskSlug != "" {
		tabText := " tab: " + snap.TaskSlug
		tabText = padRightWidth(truncateWidth(tabText, inner), inner)
		lines = append(lines, pal.cyan("│")+pal.dim(tabText)+pal.cyan("│"))
	}
	lines = append(lines, pal.cyan("╰"+strings.Repeat("─", inner)+"╯"))
	return lines
}

func buildRepos(snap Snapshot, width int, pal palette) []string {
	title := "WORKSPACE"
	if len(snap.Repos) > 1 || (len(snap.Repos) == 1 && snap.Repos[0].Branch != "") {
		title = fmt.Sprintf("REPOS (%d)", len(snap.Repos))
	}
	lines := []string{pal.bold(truncateWidth(title, width))}
	for _, r := range snap.Repos {
		plain := "• " + r.Name
		if r.Branch != "" {
			plain += " (" + r.Branch + ")"
		}
		if len(r.ActiveRoles) > 0 {
			plain += " " + strings.Join(r.ActiveRoles, ",")
		}
		lines = append(lines, truncateWidth(plain, width))
	}
	return lines
}

func buildMembers(snap Snapshot, width int, pal palette, showSubtitle bool) []string {
	header := fmt.Sprintf("MEMBERS (%d)", snap.ActiveCount)
	if snap.TotalCount != snap.ActiveCount {
		header = fmt.Sprintf("MEMBERS (%d/%d)", snap.ActiveCount, snap.TotalCount)
	}
	lines := []string{pal.bold(truncateWidth(header, width))}
	if len(snap.Members) == 0 {
		lines = append(lines, pal.dim("  (none)"))
		return lines
	}
	for _, m := range snap.Members {
		icon, colorFn := memberIndicator(m, pal)
		var tags []string
		if m.Lead {
			tags = append(tags, "lead")
		}
		if m.Readonly {
			tags = append(tags, "ro")
		}
		if m.Repo != "" {
			tags = append(tags, m.Repo)
		}
		if !m.Active {
			tags = append(tags, "standby")
		}
		if m.Pending > 0 {
			tags = append(tags, fmt.Sprintf("[%d!]", m.Pending))
		}
		label := m.Alias
		if len(tags) > 0 {
			label += " " + strings.Join(tags, " ")
		}
		text := truncateWidth(label, width-2)
		if !m.Active {
			lines = append(lines, pal.dim(icon+" "+text))
		} else {
			lines = append(lines, colorFn(icon)+" "+text)
		}
		if showSubtitle {
			var meta []string
			if m.Harness != "" {
				meta = append(meta, m.Harness)
			}
			if m.Role != "" {
				meta = append(meta, m.Role)
			}
			if len(meta) > 0 {
				sub := "  " + strings.Join(meta, " · ")
				lines = append(lines, pal.dim(truncateWidth(sub, width)))
			}
		}
	}
	return lines
}

func memberIndicator(m MemberStatus, pal palette) (string, func(string) string) {
	if !m.Active {
		return "○", pal.dim
	}
	if m.RexStatus == "blocked" || m.Phase == "blocked" || m.Phase == "failed" {
		return "!", pal.red
	}
	if m.RexStatus == "working" || m.Phase == "working" || m.Phase == "accepted" {
		return "◐", pal.yellow
	}
	if m.RexStatus == "done" || m.Phase == "completed" {
		return "✓", pal.cyan
	}
	return "●", pal.green
}

func buildWorkflow(snap Snapshot, width int, pal palette, showLabels bool) []string {
	title := "WORKFLOW"
	if snap.WorkflowInferred {
		title = "WORKFLOW (auto)"
	}
	lines := []string{pal.bold(truncateWidth(title, width))}
	if len(snap.Workflow) == 0 {
		if snap.TeamSource == "blank" {
			lines = append(lines, pal.dim(truncateWidth("  (no team.md yet)", width)))
			if showLabels {
				lines = append(lines, pal.dim(truncateWidth("  ask @lead to create", width)))
			}
		} else {
			lines = append(lines, pal.dim("  (none)"))
		}
		return lines
	}
	for _, edge := range snap.Workflow {
		from := formatEdgeEndpoint(edge.From)
		to := formatEdgeEndpoint(edge.To)
		arrow := "──▶"
		if edge.Bidirectional {
			arrow = "◀─▶"
		}
		prefix := "  "
		if edge.Recent {
			prefix = "✦ "
		}
		route := fmt.Sprintf("%s %s %s", from, arrow, to)
		if width < 26 {
			shortArrow := "→"
			if edge.Bidirectional {
				shortArrow = "↔"
			}
			route = fmt.Sprintf("%s %s %s", from, shortArrow, to)
		}
		line := prefix + truncateWidth(route, width-displayWidth(prefix))
		switch {
		case edge.Recent:
			lines = append(lines, pal.cyan(line))
		case edge.Active:
			lines = append(lines, line)
		default:
			lines = append(lines, pal.dim(line))
		}
		if showLabels && edge.Label != "" {
			lbl := "    " + edge.Label
			lines = append(lines, pal.dim(truncateWidth(lbl, width)))
		}
	}
	return lines
}

func formatEdgeEndpoint(ep string) string {
	if ep == "user" || ep == "all" {
		return ep
	}
	return "@" + ep
}

func buildActivity(snap Snapshot, width int, pal palette) []string {
	if len(snap.Recent) == 0 {
		return nil
	}
	lines := []string{pal.bold(truncateWidth("ACTIVITY", width))}
	start := 0
	if len(snap.Recent) > 4 {
		start = len(snap.Recent) - 4
	}
	for _, item := range snap.Recent[start:] {
		head := item.From + "→" + item.To
		lines = append(lines, pal.cyan(truncateWidth(head, width)))
		body := "  " + strings.TrimSpace(item.Body)
		lines = append(lines, pal.dim(truncateWidth(body, width)))
	}
	return lines
}

func buildFooter(snap Snapshot, width int, pal palette) string {
	src := snap.TeamSource
	if src == "error" {
		src = "! team.md err"
	} else if src == "" {
		src = "blank"
	} else if src == "team.md" && snap.TeamScope != "" {
		src = "team.md (" + snap.TeamScope + ")"
	}
	ts := snap.UpdatedAt.Format("15:04:05")
	gap := width - displayWidth(src) - displayWidth(ts)
	if gap < 1 {
		combined := truncateWidth(src+" "+ts, width)
		if snap.TeamSource == "error" {
			return pal.red(combined)
		}
		return pal.dim(combined)
	}
	line := src + strings.Repeat(" ", gap) + ts
	if snap.TeamSource == "error" {
		return pal.red(src) + strings.Repeat(" ", gap) + pal.dim(ts)
	}
	return pal.dim(line)
}

func stripANSI(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	inEsc := false
	for i := 0; i < len(s); i++ {
		if inEsc {
			if (s[i] >= 'A' && s[i] <= 'Z') || (s[i] >= 'a' && s[i] <= 'z') {
				inEsc = false
			}
			continue
		}
		if s[i] == '\x1b' && i+1 < len(s) && s[i+1] == '[' {
			inEsc = true
			i++
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func truncatePlainOrStyled(s string, maxCols int) string {
	plain := stripANSI(s)
	return truncateWidth(plain, maxCols)
}

// runeDisplayWidth returns terminal column width (0, 1, or 2) with CJK/fullwidth awareness.
func runeDisplayWidth(r rune) int {
	if r == 0 || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Cf, r) {
		return 0
	}
	if r < 0x20 || (r >= 0x7f && r < 0xa0) {
		return 0
	}
	if isWideRune(r) {
		return 2
	}
	return 1
}

func isWideRune(r rune) bool {
	return (r >= 0x1100 && r <= 0x115f) ||
		(r >= 0x2329 && r <= 0x232a) ||
		(r >= 0x2e80 && r <= 0x303e) ||
		(r >= 0x3040 && r <= 0x33bf) ||
		(r >= 0x3400 && r <= 0x4dbf) ||
		(r >= 0x4e00 && r <= 0xa4cf) ||
		(r >= 0xac00 && r <= 0xd7a3) ||
		(r >= 0xf900 && r <= 0xfaff) ||
		(r >= 0xfe10 && r <= 0xfe19) ||
		(r >= 0xfe30 && r <= 0xfe6f) ||
		(r >= 0xff00 && r <= 0xff60) ||
		(r >= 0xffe0 && r <= 0xffe6) ||
		(r >= 0x20000 && r <= 0x2fffd) ||
		(r >= 0x30000 && r <= 0x3fffd)
}

func displayWidth(s string) int {
	w := 0
	for _, r := range s {
		w += runeDisplayWidth(r)
	}
	return w
}

func truncateWidth(s string, maxCols int) string {
	if maxCols <= 0 {
		return ""
	}
	if displayWidth(s) <= maxCols {
		return s
	}
	if maxCols == 1 {
		return "…"
	}
	target := maxCols - 1
	var b strings.Builder
	cur := 0
	for _, r := range s {
		rw := runeDisplayWidth(r)
		if cur+rw > target {
			break
		}
		b.WriteRune(r)
		cur += rw
	}
	b.WriteRune('…')
	return b.String()
}

func padRightWidth(s string, cols int) string {
	w := displayWidth(s)
	if w >= cols {
		return s
	}
	return s + strings.Repeat(" ", cols-w)
}
