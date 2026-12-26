package tui

import (
	"strings"
	"testing"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/terminal"
)

func TestManagerResponsiveFrameAndHitBounds(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	opts := managerFixture()
	const unsafe = "中👩🏽‍💻e\u0301\x1b[2J\x1b]52;c;ignored\a\r\n"
	opts.Tasks[0].Name, opts.Tasks[0].Panes[0].Alias = unsafe, unsafe
	opts.Projects[0].Root = "/tmp/" + unsafe
	opts.OnRefresh = func() ([]*state.Task, []config.ProjectRecord, bool, error) { return nil, nil, true, nil }
	for _, events := range [][]Event{
		nil, {keyRune('s')}, {keyRune('?')}, {keyRune('p'), keyRune('?')}, {keyRune('p')}, {keyRune('r')}, {keyRune('d')}, {keyRune('p'), keyRune('f')},
		{keyRune('/'), {Kind: EventPaste, Text: unsafe}}, {{Key: KeyRight}}, {keyRune('p'), {Key: KeyRight}},
	} {
		m := NewManagerModel(opts)
		for _, ev := range events {
			m.HandleEvent(ev)
		}
		for _, w := range []int{1, 2, 3, 4, 5, 6, 7, 8, 10, 11, 13, 15, 17, 18, 19, 21, 23, 25, 26, 27, 28, 30, 32, 33, 34, 35, 36, 40, 56, 64, 81, 82, 83, 98, 110, 132} {
			for _, h := range []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 12, 17, 26} {
				frame := m.Render(w, h)
				lines := strings.Split(strings.TrimSuffix(frame, "\n"), "\n")
				if len(lines) != h || strings.ContainsAny(frame, "\x1b\r\a") || strings.Contains(frame, "ignored") {
					t.Fatalf("%dx%d unsafe frame %q", w, h, frame)
				}
				for _, line := range lines {
					if size := terminal.Width(line); size > w {
						t.Fatalf("%dx%d line width %d:\n%s", w, h, size, frame)
					}
				}
				checkHitMap(t, m.hitMap, w, h, frame)
			}
		}
		if got := m.Render(0, 1); got != "" {
			t.Fatalf("rendered into a zero-width viewport: %q", got)
		}
	}
}

func checkHitMap(t *testing.T, hits hitMap, width, height int, frame string) {
	t.Helper()
	var boxes []rect
	for _, h := range hits.previewHits {
		boxes = append(boxes, h.box)
	}
	for _, h := range hits.scopeHits {
		boxes = append(boxes, h.box)
	}
	for _, h := range hits.rowHits {
		boxes = append(boxes, h.box)
	}
	for _, buttons := range [][]hitButton{hits.buttonHits, hits.auxHits} {
		for _, h := range buttons {
			boxes = append(boxes, h.box)
		}
	}
	for i, box := range boxes {
		if box.x1 < 1 || box.y1 < 1 || box.x2 > width || box.y2 > height || box.x1 > box.x2 || box.y1 > box.y2 {
			t.Fatalf("%dx%d invalid target %+v:\n%s", width, height, box, frame)
		}
		for _, other := range boxes[:i] {
			if box.x1 <= other.x2 && box.x2 >= other.x1 && box.y1 <= other.y2 && box.y2 >= other.y1 {
				t.Fatalf("%dx%d overlapping targets %+v and %+v:\n%s", width, height, box, other, frame)
			}
		}
	}
}

func TestManagerNoColorPreservesSelectionAndGeometry(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	for _, size := range [][2]int{{34, 10}, {64, 18}, {110, 26}} {
		m := NewManagerModel(managerFixture())
		t.Setenv("NO_COLOR", "")
		styled := m.Render(size[0], size[1])
		t.Setenv("NO_COLOR", "1")
		plain := m.Render(size[0], size[1])
		if !strings.Contains(styled, terminal.Selected) || stripANSI(styled) != plain || !strings.Contains(plain, "▾ empty") || !strings.Contains(plain, "All tasks ▾") || !strings.Contains(plain, "› ") || strings.Contains(plain, "╰─") {
			t.Fatalf("color mode changed identity or geometry:\n%s", plain)
		}
	}
}
