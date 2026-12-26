package tui

import (
	"strings"

	"github.com/smarticen/rex-ade/internal/terminal"
)

type rect struct{ x1, y1, x2, y2 int } // 1-based, inclusive terminal cells

func (r rect) contains(x, y int) bool {
	return x >= r.x1 && x <= r.x2 && y >= r.y1 && y <= r.y2
}

type hitScope struct {
	box   rect
	scope Scope
}
type hitButton struct {
	box    rect
	action string
}
type hitRow struct {
	box     rect
	id      treeKey
	index   int
	foldEnd int // disclosure occupies the leading cells of a project row
}

// A map belongs to exactly one drawn frame. No invisible controls survive a
// resize, change of context, or transition into a confirmation dialog.
type hitMap struct {
	previewHits         []previewHit
	scopeHits           []hitScope
	rowHits             []hitRow
	auxHits, buttonHits []hitButton
}

type frame struct {
	*ManagerModel
	w, h  int
	lines []string
	color bool
}

func (m *ManagerModel) Render(width, height int) string {
	m.hitMap = hitMap{}
	if width <= 0 || height <= 0 {
		return ""
	}
	m.expireStatus()
	f := frame{m, width, height, make([]string, height), terminal.ColorEnabled()}
	switch {
	case m.mode == modeScope:
		f.scopeMenu()
	case m.mode == modeActions:
		f.menu()
	case m.mode == modeConfirmDelete || m.mode == modeConfirmForget:
		f.confirmation()
	case m.editingName():
		f.nameDialog()
	default:
		f.browser()
	}
	for y, line := range f.lines {
		f.lines[y] = terminal.Band(f.color, terminal.Canvas+terminal.Text, line, width)
	}
	return strings.Join(f.lines, "\n") + "\n"
}

func (f *frame) style(code, text string) string {
	return terminal.Style(f.color, code, text)
}

// Highlight only a visible match. Searches may also hit metadata such as
// an ID or a pane alias that does not appear in a compact tree row.
func (f *frame) match(code, text string) string {
	q := strings.TrimSpace(f.query)
	if q == "" || !f.color {
		return f.style(code, text)
	}
	before, match, after := terminal.MatchSpan(text, q)
	if match == "" {
		return f.style(code, text)
	}
	return f.style(code, before) + f.style(code+terminal.SearchMatch, match) + f.style(code, after)
}

// Measure after clipping. The returned cells are the only coordinates used
// for pointer input, including when a label contains wide graphemes.
func (f *frame) write(y int, code, label string) rect {
	left := terminal.Width(f.lines[y])
	text := terminal.Clip(label, f.w-left)
	f.lines[y] += f.style(code, text)
	return rect{left + 1, y + 1, left + terminal.Width(text), y + 1}
}

func (f *frame) align(y, column int) {
	f.lines[y] = terminal.PadRight(f.lines[y], column)
}

func (f *frame) aux(y int, name, code, text string) {
	box := f.write(y, code, text)
	if box.x1 <= box.x2 {
		f.auxHits = append(f.auxHits, hitButton{box, name})
	}
}

// Margins collapse before any interactive content. Keep the reading span
// bounded in an ultrawide window without changing terminal coordinates.
func (f *frame) margin() int {
	switch {
	case f.w >= 110:
		return max(3, (f.w-158)/2)
	case f.w >= 64:
		return 2
	case f.w >= 30:
		return 1
	}
	return 0
}

func (f *frame) browser() {
	x := f.margin()
	top, bottom := 0, f.h
	// Fold and refresh keep the search and first project on the same row.
	full := len(f.tasks) + len(f.groups)
	dense := f.h < 13 || full > f.h-7
	if f.h >= 4 {
		if !dense && f.h >= 18 {
			bottom--
		}
		bottom--
		f.footer(bottom)
		if !dense || (bottom > 3 && f.statusMsg != "") {
			bottom--
			if f.statusMsg != "" {
				code := terminal.Subtle
				if f.statusErr {
					code = terminal.Bad
				}
				f.align(bottom, x)
				f.write(bottom, code, terminal.Truncate(f.statusMsg, f.w-2*x))
			}
		}
	}
	if !dense && f.h >= 18 {
		top++
	}
	if f.details && f.selectedTask() != nil {
		f.detailPage(top, bottom-top)
		return
	}
	w := f.w - 2*x
	h := bottom - top
	left := w
	previewY, previewX, previewH := top, x, h
	wide := w >= 82 && h >= 7 && len(f.nodes) != 0
	if wide {
		gap := min(7, max(3, w/22))
		left = (w - gap) / 2
		previewX = x + left + gap
	}
	if h >= 2 || f.mode == modeSearch {
		f.header(top, x, left)
		top++
		h--
		if !dense && h > full {
			top++
			h--
		}
	}
	if h <= 0 {
		return
	}
	compact := !wide && len(f.nodes) > 0 && f.w >= 28 && h >= 10
	if compact {
		// A small inspector stays below the tree. In side panes let the
		// tree have every row and keep the details one key away.
		previewH = min(4, h/4)
		h -= previewH + 1
		previewY = top + h + 1
	}
	f.tree(top, x, left, h)
	if wide || compact {
		f.preview(previewY, previewX, x+w-previewX, previewH, compact)
	}
}

// Search and the active filter share one row. The filter opens a list of
// scopes, so only the current scope competes with the project names.
func (f *frame) header(y, x, w int) {
	f.align(y, x)
	filter := ""
	if w >= 8 && f.mode != modeSearch {
		name := scopeNames[f.scope]
		if w < 26 {
			name = shortScopes[f.scope]
		}
		filter = name + " ▾"
		if terminal.Width(filter)+3 > w {
			filter = "▾"
		}
	}
	field := w - terminal.Width(filter)
	if filter != "" {
		field -= 2
	}
	space := field
	if f.mode == modeSearch {
		if field > 3 {
			f.write(y, terminal.Accent, "/ ")
			space -= 2
		}
		f.editorLine(y, space)
	} else if f.query != "" {
		clear := ""
		if field > 7 {
			clear = " ×"
		}
		f.aux(y, "search", terminal.Text, terminal.Truncate("/ "+f.query, field-terminal.Width(clear)))
		if clear != "" {
			f.align(y, x+field-2)
			f.aux(y, "clear", terminal.Accent, clear)
		}
	} else if field > 0 {
		label := "/"
		if field >= 10 {
			label = " Search"
			if field >= 30 {
				label = " Search projects and tasks"
			}
			label = terminal.PadRight(label, field-2) + "/ "
		}
		f.aux(y, "search", terminal.Surface+terminal.Muted, label)
	}
	if filter != "" {
		f.align(y, x+w-terminal.Width(filter))
		f.aux(y, "scope", terminal.Subtle, filter)
	}
}

func (f *frame) editorLine(y, width int) {
	if width < 1 {
		return
	}
	left := terminal.Tail(f.editor.left, width-1)
	f.write(y, terminal.Text, left)
	f.write(y, terminal.Key, "▏")
	f.write(y, terminal.Text, terminal.Truncate(f.editor.right, width-1-terminal.Width(left)))
}
