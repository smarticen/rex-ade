package layout

import (
	"fmt"
	"maps"
	"os"
	"strings"

	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/terminal"
)

const teamWidthWithShell = 0.76

// Arrange the final tree only once its members are registered. Resizing is
// cosmetic. A failed resize must never undo an otherwise usable task.
func (s *Scheduler) arrange(plan *taskPlan, result launched) {
	t := plan.task
	anchor, lead := plan.anchor, result.blocks[0]
	board := result.board.ID
	ratio := float64(t.Layout.BoardRatio) / 100
	if t.Layout.KeepShell && anchor.ID != "" {
		s.resize(t.SessionID, "horizontal", lead.ID, anchor.ID, teamWidthWithShell)
		ratio /= teamWidthWithShell
	}
	fit := func() {
		if board != "" {
			s.resize(t.SessionID, "horizontal", board, lead.ID, ratio)
		}
		if len(result.blocks) > 1 {
			s.resize(t.SessionID, "horizontal", lead.ID, result.blocks[1].ID, t.Layout.LeadWorkerRatio)
		}
	}
	fit()
	s.balanceWorkers(t.SessionID, result.blocks[1:])
	if anchor.ID == "" || t.Layout.KeepShell {
		return
	}
	current, err := rex.Inspect(s.Client, anchor.ID)
	if err != nil || !samePane(anchor, current) {
		s.warn(fmt.Errorf("launcher %s changed during startup, leaving it open", anchor.ID))
		return
	}
	if err := s.Client.CloseBlock(anchor.ID); err != nil {
		s.warn(fmt.Errorf("launcher %s retained: %w", anchor.ID, err))
		return
	}
	// Rex recalculates the parent's split after removing the launcher.
	fit()
}

func samePane(a, b rex.Block) bool {
	return a.ID != "" && a.ID == b.ID && a.WindowID == b.WindowID && a.SessionID == b.SessionID && a.Label == b.Label
}

func (s *Scheduler) resize(session, direction, before, after string, ratio float64) {
	if err := s.Client.ResizePane(session, direction, before, after, ratio); err != nil {
		s.warn(fmt.Errorf("resize %s and %s: %w", before, after, err))
	}
}

// Each split divides the previous bottom pane. Give it one share of the
// remaining height, so four workers occupy quarters instead of 1/2,1/4,...
func (s *Scheduler) balanceWorkers(session string, workers []rex.Block) {
	if len(workers) < 3 {
		return
	}
	for i := 0; i+1 < len(workers); i++ {
		s.resize(session, "vertical", workers[i].ID, workers[i+1].ID, 1/float64(len(workers)-i))
	}
}

func pickBoardLabel(blocks []rex.Block) string {
	for i := 1; ; i++ {
		label := "workflow"
		if i > 1 {
			label = fmt.Sprintf("workflow-%d", i)
		}
		used := false
		for _, blk := range blocks {
			if strings.EqualFold(blk.Label, label) {
				used = true
				break
			}
		}
		if !used {
			return label
		}
	}
}

func (s *Scheduler) spawnBoardBlock(sessionID, windowID, anchorID string, ratio int, label, cwd string, env map[string]string, root, pinTeamFile string) (rex.Block, error) {
	binary, execErr := os.Executable()
	if execErr != nil || binary == "" {
		binary = "rex-ade"
	}
	boardEnv := maps.Clone(env)
	terminal.ForwardTheme(boardEnv)
	boardCmd := []string{binary, "board", "--sidebar", "--session", sessionID, "--window", windowID, "--root", root}
	if pinTeamFile != "" {
		boardCmd = append(boardCmd, "--team-file", pinTeamFile)
	}
	return s.Client.SplitBlock(rex.SplitRequest{
		SessionID:   sessionID,
		WindowID:    windowID,
		AnchorBlock: anchorID,
		Direction:   "left",
		Ratio:       ratio,
		Label:       label,
		Cwd:         cwd,
		Command:     boardCmd,
		Env:         boardEnv,
		Focus:       false,
	})
}
