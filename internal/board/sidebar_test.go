package board

import (
	"context"
	"strings"
	"testing"

	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/terminal"
)

func TestSidebarStaysStackedWhileResizing(t *testing.T) {
	s := sampleBoard()
	s.Members[2].Role = "Task lead, integration and delivery"
	v := viewport{canFocus: true}
	v.show(s)
	for _, width := range []int{24, 38, 72, 90, 160, 20} {
		r := RenderOptions{Sidebar: true, Width: width, Height: 36}
		for _, frame := range []string{v.draw(r), Render(s, r)} {
			prev := -1
			lines := strings.Split(frame, "\n")
			for _, title := range []string{"Members", "Messages", "Workflow", "Repositories"} {
				pos := -1
				for i, line := range lines {
					if strings.HasPrefix(strings.TrimSpace(line), title) {
						pos = i
						break
					}
				}
				if pos <= prev {
					t.Fatalf("wrong %s position at width %d\n%s", title, width, frame)
				}
				prev = pos
			}
			if strings.Contains(frame, "Task lead") || strings.Contains(frame, "Requirements") || !strings.Contains(frame, "Blocked") || !strings.Contains(frame, "@reviewer") {
				t.Fatalf("bad member or route at width %d\n%s", width, frame)
			}
		}
		if v.input(terminal.Event{Key: terminal.KeyEnter}) != focus || v.selected != "review" {
			t.Fatalf("focus lost at width %d", width)
		}
	}
	full := Render(s, RenderOptions{Width: 140})
	if !strings.Contains(full, "Task lead") || !strings.Contains(full, "Requirements") || !strings.Contains(strings.Split(full, "\n")[1], "Messages") {
		t.Fatalf("standalone board lost detail or second column\n%s", full)
	}
}

type measuredBoard struct {
	*boardClient
	ratio float64
}

func (c *measuredBoard) PaneRatio(session, window, left, right string) (float64, error) {
	return c.ratio, nil
}

func TestSidebarCorrectsOnlyAnOwnedBalancedSplit(t *testing.T) {
	opts, client := boundBoard(t)
	opts.BlockID, opts.TaskSlug = "board", "stable"
	client.Blocks["board"] = rex.Block{ID: "board", Label: "workflow", SessionID: opts.SessionID, WindowID: opts.WindowID}
	observed := &measuredBoard{boardClient: client}
	opts.Client = observed
	mutate(t, opts, func(reg *state.Registry) {
		reg.Tasks["stable"].Layout = state.TaskLayout{ShowBoard: true, BoardBlock: "board", BoardRatio: 19}
	})
	for _, tc := range []struct {
		ratio  float64
		adjust bool
	}{{0.5, true}, {1.0 / 3, true}, {0.19, false}, {0.294, false}, {0, false}} {
		observed.ratio = tc.ratio
		observed.Resizes = nil
		checkSidebar(context.Background(), opts)
		want := rex.ResizeCall{SessionID: "session", Direction: "horizontal", BeforeBlockID: "board", AfterBlockID: "lead", Ratio: 0.19}
		if tc.adjust && (len(observed.Resizes) != 1 || observed.Resizes[0] != want) || !tc.adjust && len(observed.Resizes) > 0 {
			t.Fatalf("ratio %v, got %+v", tc.ratio, observed.Resizes)
		}
	}
	observed.ratio = .5
	stale := opts
	stale.BlockID = "other"
	checkSidebar(context.Background(), stale)
	mutate(t, opts, func(reg *state.Registry) { reg.Agents["lead"].Released = true })
	checkSidebar(context.Background(), opts)
	if len(observed.Resizes) > 0 {
		t.Fatalf("resized an unowned pane %+v", observed.Resizes)
	}
}
