package tui

import (
	"fmt"
	"strings"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/display"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/team"
	"github.com/smarticen/rex-ade/internal/terminal"
)

// A preview is composed in local cell coordinates. It can dock to the side,
// collapse under the list or occupy a scrollable full-width detail page.
type preview struct {
	*frame
	width, height int
	compact       bool
	content       []string
	targets       []previewHit
}

type previewHit struct {
	box    rect
	taskID string
	pane   int // one-based member, zero for a task in a project's recent list
}

func (f *frame) preview(y, x, w, h int, compact bool) {
	p := preview{frame: f, width: w, height: h, compact: compact}
	if f.selectedProjectRec() != nil {
		p.project(f.selectedProjectRec())
	} else {
		p.task(f.selectedTask())
	}
	for i, line := range p.content {
		f.align(y+i, x)
		f.write(y+i, "", line)
	}
	for _, hit := range p.targets {
		hit.box.x1 += x
		hit.box.x2 += x
		hit.box.y1 += y
		hit.box.y2 += y
		f.previewHits = append(f.previewHits, hit)
	}
}

func (p *preview) remaining() int { return p.height - len(p.content) }

func (p *preview) line(code, text string) {
	if p.details || p.remaining() > 0 {
		p.content = append(p.content, p.style(code, terminal.Truncate(text, p.width)))
	}
}

func (p *preview) pair(left, right string) {
	if right != "" && p.width >= terminal.Width(right)+5 {
		room := p.width - terminal.Width(right)
		left = terminal.PadRight(terminal.Truncate(left, room-1), room) + right
	}
	p.line("", left)
}

func (p *preview) teamScope(key, task, file string) string {
	resolved, err := team.Resolve(team.ResolveOptions{
		Paths: p.opts.Paths, ProjectKey: key, TaskID: task, TaskTeamFile: file,
	})
	if err != nil {
		return "Team unavailable"
	}
	if resolved.Exists {
		if resolved.Scope == team.ScopeProject {
			return "Project team"
		}
		return "Task team"
	}
	return "No team file"
}

func (p *preview) path(root, key string) {
	text := terminal.Tail(shortPath(root), p.width)
	if label := p.labels[root]; label.Tag != "" && terminal.Width(label.Name) >= p.width {
		text = p.projectLabel(root, key, p.width)
	}
	p.line(terminal.Muted, text)
}

func (p *preview) project(rec *config.ProjectRecord) {
	info := p.current().group
	active, closed := 0, 0
	for _, t := range info.matched {
		switch t.Status {
		case state.TaskStatusActive:
			active++
		case state.TaskStatusClosed:
			closed++
		}
	}
	summary := quantity(len(info.matched), "task")
	if active+closed == len(info.matched) && len(info.matched) > 0 {
		summary = fmt.Sprintf("%d active · %d closed", active, closed)
	}
	scope := p.teamScope(rec.Key, "", "")
	if p.compact {
		p.path(rec.Root, rec.Key)
		p.pair(p.style(terminal.Subtle, summary), p.style(terminal.Muted, scope))
	} else {
		p.line(terminal.Text+terminal.Bold, p.projectLabel(rec.Root, rec.Key, p.width))
		p.path(rec.Root, rec.Key)
		p.line("", "")
		p.pair(p.style(terminal.Subtle, summary), p.style(terminal.Muted, scope))
	}
	if len(rec.Repos) > 0 && p.remaining() >= 3 {
		p.line("", "")
		p.line(terminal.Text+terminal.Bold, quantity(len(rec.Repos), "repo"))
		names := terminal.Clean(strings.Join(rec.Repos, ", "))
		p.line(terminal.Subtle, names)
	}
	if len(info.matched) == 0 || p.remaining() < 3 {
		return
	}
	p.line("", "")
	p.line(terminal.Text+terminal.Bold, "Recent tasks")
	for _, t := range info.matched {
		if p.remaining() <= 0 {
			break
		}
		status, color := taskStatus(t)
		name := p.taskSubject(t, p.width-terminal.Width(status)-1)
		row := len(p.content) + 1
		p.targets = append(p.targets, previewHit{rect{1, row, p.width, row}, t.ID, 0})
		p.pair(p.style(terminal.Subtle, name), p.style(color, status))
	}
}

type taskPlan struct {
	linked                      int
	panes                       []state.TaskPane
	layout                      state.TaskLayout
	summary, code, board, scope string
}

func (p *preview) plan(t *state.Task) taskPlan {
	key := t.Project
	if key == "" && t.Root != "" {
		key = config.ProjectKey(t.Root)
	}
	plan := taskPlan{panes: p.taskPanes(t), layout: t.Layout, scope: p.teamScope(key, t.ID, t.TeamFile)}
	restoring := t.Status != state.TaskStatusActive
	if restoring {
		plan.layout = plan.layout.Restored(p.restore.NoBoard, p.restore.KeepShell)
	}
	plan.board = "Board off"
	if plan.layout.ShowBoard {
		plan.board = "Board on"
		if plan.layout.BoardRatio > 0 {
			plan.board = fmt.Sprintf("Board %d%%", plan.layout.BoardRatio)
		}
	}
	plan.linked = linkedPanes(plan.panes)
	n := len(plan.panes)
	switch {
	case n == 0:
		plan.summary, plan.code = "No panes", terminal.Muted
	case restoring && p.restore.Fresh:
		plan.summary, plan.code = quantity(n, "new chat"), terminal.Subtle
	default:
		plan.summary = fmt.Sprintf("%d/%d linked", plan.linked, n)
		plan.code = terminal.Subtle
	}
	return plan
}

func (p *preview) task(t *state.Task) {
	v := p.plan(t)
	status, ink := taskStatus(t)
	if p.compact {
		p.pair(p.style(ink, status), p.style(v.code, v.summary))
		p.path(t.Root, t.Project)
		if p.remaining() > 0 {
			p.pair(p.style(terminal.Muted, v.scope), p.style(terminal.Muted, v.board))
		}
		return
	}
	title := p.style(terminal.Bold, p.titles[t])
	if tag := p.tags[t]; tag != "" {
		title += p.style(terminal.Muted, "  "+tag)
	}
	p.pair(title, p.style(ink, status))
	p.path(t.Root, t.Project)
	p.line("", "")
	if p.height >= 15 {
		p.line("", "")
	}

	// A closed tab has a known restore plan. Live tabs can be rearranged
	// in Rex, so never show saved proportions as the current geometry.
	n := len(v.panes)
	canMap := t.Status != state.TaskStatusActive && !v.layout.KeepShell &&
		n > 0 && v.panes[0].Lead && (n > 1 || v.layout.ShowBoard) && n <= 6
	if canMap && p.window(t.ID, v) {
		return
	}

	p.pair(p.style(terminal.Bold, "Members"), p.style(v.code, v.summary))
	if p.remaining() > n+3 && n > 0 {
		p.line("", "")
	}
	for i, pane := range v.panes {
		if p.remaining() <= 0 {
			break
		}
		if p.remaining() == 1 && i < n-1 {
			p.line(terminal.Muted, fmt.Sprintf("+ %d more", n-i))
			break
		}
		row := len(p.content) + 1
		p.targets = append(p.targets, previewHit{rect{1, row, p.width, row}, t.ID, i + 1})
		code := terminal.Text
		if pane.Lead {
			code += terminal.Bold
		}
		label := "  " + terminal.Clean(pane.Alias)
		harness := display.HarnessName(pane.Harness)
		if pane.AgentSessionID != "" && v.linked != n {
			harness += "  ✓"
		}
		p.pair(p.style(code, label), p.style(terminal.Muted, harness))
	}
	if p.remaining() > 1 {
		p.line("", "")
	}
	p.pair(p.style(terminal.Muted, v.scope), p.style(terminal.Muted, v.board))
}

// Each labeled region is the click target for the corresponding pane.
// If there is no space for meaningful labels, use the member list.
func (p *preview) window(id string, v taskPlan) bool {
	workers := len(v.panes) - 1
	board, worker := 0, 0
	lead := p.width
	if v.layout.ShowBoard {
		board = p.width * v.layout.BoardRatio / 100
		if board < 3 {
			return false
		}
		lead -= board + 1
	}
	if workers > 0 {
		leadSpace := lead - 1
		lead = int(float64(leadSpace) * v.layout.LeadWorkerRatio)
		worker = leadSpace - lead
		if worker < 9 {
			return false
		}
	}
	if lead < 9 {
		return false
	}
	cell := 3
	if workers <= 1 {
		cell = 5
	}
	if workers >= 2 && p.remaining() >= workers*5+4 {
		cell = 4
	}
	height := max(1, workers)*(cell+1) - 1
	if p.remaining() < height+4 {
		return false
	}
	p.pair(p.style(terminal.Bold, "Window"), p.style(terminal.Muted, v.board))
	p.line("", "")
	for y := 0; y < height; y++ {
		var row string
		add := func(w, h, offset, number int, code string) {
			if row != "" {
				row += " "
			}
			label := ""
			if number == 0 {
				if offset == h/2 {
					label = "≡"
					if w >= 5 {
						label = "Board"
					}
				}
			} else {
				x, r := terminal.Width(row)+1, len(p.content)+1
				p.targets = append(p.targets, previewHit{rect{x, r, x + w - 1, r}, id, number})
				pane := v.panes[number-1]
				switch offset - (h-2)/2 {
				case 0:
					label = terminal.Clean(pane.Alias)
					code += terminal.Bold
				case 1:
					label = display.HarnessName(pane.Harness)
					if pane.AgentSessionID != "" && v.linked != len(v.panes) {
						label += " ✓"
					}
					code += terminal.Muted
				}
			}
			label = terminal.Truncate(label, w)
			text := strings.Repeat(" ", (w-terminal.Width(label))/2) + label
			row += terminal.Band(p.color, code, text, w)
		}
		if board > 0 {
			add(board, height, y, 0, terminal.BoardTile)
		}
		add(lead, height, y, 1, terminal.LeadTile)
		if workers > 0 && y%(cell+1) < cell {
			add(worker, cell, y%(cell+1), y/(cell+1)+2, terminal.WorkerTile)
		}
		p.line("", row)
	}
	p.line("", "")
	p.pair(p.style(terminal.Muted, v.scope), p.style(v.code, v.summary))
	return true
}

func (f *frame) detailPage(y, height int) {
	x := f.margin()
	w := f.w - 2*x
	t := f.selectedTask()
	if height >= 2 {
		f.align(y, x)
		f.aux(y, "back", terminal.Key, terminal.Clip("← Back", w))
		if w > 9 {
			f.write(y, terminal.Text+terminal.Bold, "   "+f.subject(w-9))
		}
		y++
		height--
	}
	if w > 1 {
		w--
	}
	p := preview{frame: f, width: w, height: height}
	p.detailsContent(t)
	f.detailRows, f.detailLimit = height, max(0, len(p.content)-height)
	f.clampDetail()
	for i := 0; i < height && i+f.detailScroll < len(p.content); i++ {
		f.align(y+i, x)
		f.write(y+i, "", p.content[f.detailScroll+i])
		if f.detailLimit > 0 && f.w-2*x > 1 {
			f.align(y+i, x+w)
			code, mark := terminal.Rule, "│"
			if i == f.detailScroll*(height-1)/f.detailLimit {
				code, mark = terminal.Accent, "┃"
			}
			f.write(y+i, code, mark)
		}
	}
}

// Expanded metadata is never irretrievably truncated, even in a side pane.
func (p *preview) wrap(code, text string) {
	for text != "" {
		chunk := terminal.Clip(text, p.width)
		if chunk == "" {
			p.line(code, "…")
			return
		}
		if len(chunk) < len(text) {
			if split := strings.LastIndexAny(chunk, "/- ") + 1; split > len(chunk)/2 {
				chunk = chunk[:split]
			}
		}
		p.line(code, chunk)
		text = text[len(chunk):]
	}
}

func (p *preview) detailsContent(t *state.Task) {
	v := p.plan(t)
	status, color := taskStatus(t)
	p.pair(p.style(color, status), p.style(v.code, v.summary))
	p.wrap(terminal.Subtle, terminal.Clean(t.Root))
	p.wrap(terminal.Muted, v.scope+"  ·  "+v.board)
	p.line("", "")
	p.wrap(terminal.Muted, "ID       "+terminal.Clean(t.ID))
	if !t.CreatedAt.IsZero() {
		p.wrap(terminal.Muted, "Created  "+t.CreatedAt.Local().Format("Jan 2, 2006  15:04"))
	}
	if t.Status != state.TaskStatusActive && !t.ClosedAt.IsZero() {
		p.wrap(terminal.Muted, "Closed   "+t.ClosedAt.Local().Format("Jan 2, 2006  15:04"))
	} else if !t.UpdatedAt.IsZero() {
		p.wrap(terminal.Muted, "Updated  "+t.UpdatedAt.Local().Format("Jan 2, 2006  15:04"))
	}
	if t.ResumeCount > 0 {
		p.wrap(terminal.Muted, "Resumed  "+quantity(t.ResumeCount, "time"))
	}
	for i, pane := range v.panes {
		p.line("", "")
		if p.focusPane == i+1 {
			p.detailScroll = len(p.content)
			p.focusAlias = pane.Alias
		}
		mark, code := "  ", terminal.Text
		if pane.Lead {
			mark, code = "  ", terminal.Text
		}
		engine := display.HarnessName(pane.Harness)
		if pane.Model != "" && pane.Model != "default" {
			engine += "/" + terminal.Clean(pane.Model)
		}
		if pane.Alias != "" && pane.Alias == p.focusAlias {
			code = terminal.SelectionBG + code
			mark = "› "
		}
		p.wrap(code+terminal.Bold, mark+terminal.Clean(pane.Alias)+"  "+engine)
		access := terminal.Clean(pane.Permission)
		if pane.ReviewOnly && access != "readonly" {
			access = strings.TrimSpace("review  " + access)
		}
		if access != "" {
			p.wrap(terminal.Subtle, "  "+access)
		}
		if pane.AgentSessionID != "" {
			p.wrap(terminal.Muted, "  "+terminal.Clean(pane.AgentSessionID))
		}
		if pane.Repo != "" {
			p.wrap(terminal.Muted, "  "+terminal.Clean(pane.Repo))
		}
		if pane.WorkDir != "" && pane.WorkDir != t.Root && pane.WorkDir != pane.Repo {
			p.wrap(terminal.Muted, "  "+shortPath(pane.WorkDir))
		}
	}
	p.focusPane = 0
}
