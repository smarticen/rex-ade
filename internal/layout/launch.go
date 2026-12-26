package layout

import (
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/team"
)

// creation tracks only resources returned by this launch. Rollback always
// leaves the original pane and any other user-owned blocks alone.
type creation struct {
	client    rex.Client
	blocks    []rex.Block
	warn      func(error)
	contexts  []string
	committed bool
}

func (c *creation) prepare(p panePlan) error {
	if err := p.writeContext(); err != nil {
		return err
	}
	if p.prompt != "" {
		c.contexts = append(c.contexts, p.ContextFile)
	}
	return nil
}

func (c *creation) rollback() {
	if c.committed {
		return
	}
	for _, b := range slices.Backward(c.blocks) {

		current, err := rex.Inspect(c.client, b.ID)
		if err != nil || current.ID != b.ID || current.WindowID != b.WindowID || current.SessionID != b.SessionID || b.Label != "" && current.Label != b.Label {
			if c.warn != nil {
				c.warn(fmt.Errorf("skipped cleanup of missing or changed pane %s", b.ID))
			}
			continue
		}
		if err := c.client.CloseBlock(b.ID); err != nil && c.warn != nil {
			c.warn(fmt.Errorf("remove incomplete pane %s: %w", b.ID, err))
		}
	}
	for _, path := range c.contexts {
		_ = os.Remove(path)
	}
}

// Check the returned ID against every pane that existed before this operation.
// Even a malformed reply must not put the user's launcher in our rollback list.
func (c *creation) track(b rex.Block, sessionID, windowID, label string, existing []rex.Block) error {
	if b.ID == "" || b.WindowID == "" || b.SessionID != sessionID || (windowID != "" && b.WindowID != windowID) {
		return fmt.Errorf("unexpected Rex pane identity for %s", label)
	}
	for _, old := range existing {
		if old.ID == b.ID {
			return fmt.Errorf("Rex returned existing pane %s", b.ID)
		}
	}
	for _, created := range c.blocks {
		if created.ID == b.ID {
			return fmt.Errorf("duplicate new pane %s", b.ID)
		}
	}
	c.blocks = append(c.blocks, b)
	if label != "" && b.Label != label {
		return fmt.Errorf("unexpected label for %s", label)
	}
	return nil
}

// verify catches children that exited at startup and inconsistent CLI replies
// before persisting a broken layout or closing a working launcher.
func (c *creation) verify(session, window string, required ...rex.Block) (map[string]bool, error) {
	live, err := c.client.ListBlocks(session, window)
	if err != nil {
		return nil, fmt.Errorf("verify new layout: %w", err)
	}
	byID := make(map[string]rex.Block, len(live))
	for _, b := range live {
		if b.SessionID != session || b.WindowID != window || b.ID == "" || byID[b.ID].ID != "" {
			return nil, fmt.Errorf("inconsistent Rex block list")
		}
		byID[b.ID] = b
	}
	for _, b := range append(required, c.blocks...) {
		if !samePane(b, byID[b.ID]) {
			return nil, fmt.Errorf("pane %s exited or changed during startup", b.Label)
		}
	}
	return blockIDs(live), nil
}

func blockIDs(blocks []rex.Block) map[string]bool {
	ids := make(map[string]bool, len(blocks))
	for _, b := range blocks {
		ids[b.ID] = true
	}
	return ids
}

func workerRequest(lead rex.Block, previous string, p panePlan) rex.SplitRequest {
	req := rex.SplitRequest{SessionID: lead.SessionID, WindowID: lead.WindowID,
		AnchorBlock: lead.ID, Direction: "right", Ratio: 35, Label: p.Alias, Cwd: p.WorkDir,
		Command: p.command, Env: p.env}
	if previous != "" {
		req.AnchorBlock = previous
		req.Direction = "down"
		req.Ratio = 0
	}
	return req
}

type launched struct {
	blocks   []rex.Block
	board    rex.Block
	window   rex.Window
	focusErr error
}

func (s *Scheduler) launch(plan *taskPlan) (launched, error) {
	t := plan.task
	if len(plan.panes) == 0 || !plan.panes[0].Lead {
		return launched{}, fmt.Errorf("task requires a lead pane")
	}
	txn := creation{client: s.Client, warn: s.warn}
	defer txn.rollback()
	seen := map[string]bool{}
	for _, b := range plan.existing {
		seen[team.AliasKey(b.Label)] = true
	}
	for _, p := range plan.panes {
		key := team.AliasKey(p.Alias)
		if key == "" || seen[key] {
			return launched{}, fmt.Errorf("pane label already in use: %s", p.Alias)
		}
		seen[key] = true
		if err := txn.prepare(p); err != nil {
			return launched{}, err
		}
	}
	var result launched
	first := plan.panes[0]
	var lead rex.Block
	var err error
	now := time.Now().UTC()
	if plan.anchor.ID != "" {
		lead, err = s.Client.SplitBlock(rex.SplitRequest{
			SessionID: t.SessionID, WindowID: t.WindowID, AnchorBlock: plan.anchor.ID,
			Direction: "left", Ratio: 72, Label: first.Alias, Cwd: first.WorkDir, Command: first.command, Env: first.env, Focus: true,
		})
		if err != nil {
			return launched{}, err
		}
		if err = txn.track(lead, t.SessionID, t.WindowID, first.Alias, plan.existing); err != nil {
			return launched{}, err
		}
		result.window = rex.Window{ID: t.WindowID, SessionID: t.SessionID}
	} else {
		existing, err := s.Client.ListBlocks(t.SessionID, "")
		if err != nil {
			return launched{}, err
		}
		plan.existing = existing
		result.window, lead, err = s.Client.CreateWindow(t.SessionID, "task:"+t.DisplayName(), first.WorkDir, first.command, first.env)
		if err != nil {
			return launched{}, err
		}
		for _, old := range existing {
			if old.WindowID == result.window.ID {
				return launched{}, fmt.Errorf("Rex returned existing window %s", result.window.ID)
			}
		}
		t.WindowID = result.window.ID
		if err = txn.track(lead, t.SessionID, t.WindowID, "", existing); err != nil {
			return launched{}, err
		}
		if t.WindowID == "" || result.window.SessionID != t.SessionID {
			return launched{}, fmt.Errorf("unexpected task window identity")
		}
		if err = s.Client.SetBlockLabel(lead.ID, first.Alias); err != nil {
			return launched{}, fmt.Errorf("label %s: %w", first.Alias, err)
		}
		lead.Label = first.Alias
		txn.blocks[0] = lead
	}
	result.blocks = append(result.blocks, lead)
	if t.Layout.ShowBoard {
		label := "workflow"
		if plan.anchor.ID != "" {
			label = pickBoardLabel(plan.existing)
		}
		result.board, err = s.spawnBoardBlock(t.SessionID, t.WindowID, lead.ID, t.Layout.BoardRatio, label, first.WorkDir, first.env, t.Root, plan.boardTeamFile)
		if err != nil {
			return launched{}, fmt.Errorf("open workflow: %w", err)
		}
		if err = txn.track(result.board, t.SessionID, t.WindowID, label, plan.existing); err != nil {
			return launched{}, err
		}
	}
	t.Layout.BoardBlock = result.board.ID
	previous := ""
	for _, p := range plan.panes[1:] {
		b, err := s.Client.SplitBlock(workerRequest(lead, previous, p))
		if err != nil {
			return launched{}, fmt.Errorf("open %s: %w", p.Alias, err)
		}
		if err = txn.track(b, t.SessionID, t.WindowID, p.Alias, plan.existing); err != nil {
			return launched{}, err
		}
		result.blocks = append(result.blocks, b)
		previous = b.ID
	}
	live, err := txn.verify(t.SessionID, t.WindowID)
	if err != nil {
		return launched{}, err
	}
	if err := s.commitLayout(plan, result.blocks, live, now); err != nil {
		return launched{}, err
	}
	txn.committed = true

	// The launcher may receive SIGHUP on close. All bindings are durable first.
	s.arrange(plan, result)
	if plan.anchor.ID == "" {
		result.focusErr = s.Client.FocusSession(t.SessionID)
	}
	return result, nil
}

func (s *Scheduler) commitLayout(plan *taskPlan, blocks []rex.Block, live map[string]bool, now time.Time) error {
	t := plan.task
	return state.Update(s.Paths.StateDir, func(reg *state.Registry) error {
		// A launcher can outlive all the agents from a previous task. Close its
		// stale record in the same commit so this tab has only one owner.
		for _, other := range reg.Tasks {
			if other.ID == t.ID || other.Status != state.TaskStatusActive || other.SessionID != t.SessionID || other.WindowID != t.WindowID {
				continue
			}
			reg.ObserveTab(other, live, now)
			if other.Status == state.TaskStatusActive {
				return fmt.Errorf("task %s still active in this tab", other.ID)
			}
		}
		current := reg.Tasks[t.ID]
		if plan.before == nil {
			if current != nil {
				return fmt.Errorf("task ID already exists: %s", t.ID)
			}
			t.CreatedAt = now
		} else {
			if !current.SameLayout(plan.before) {
				return fmt.Errorf("task %s changed during restore", t.ID)
			}
			if err := plan.checkRestoreLinks(reg, current); err != nil {
				return err
			}
			reg.ReleaseTask(current)
			t.Name = current.Name
			// Keep discoveries made for individually closed, unrestored panes.
			t.Panes = append(t.Panes[:0], current.Panes...)
			t.ResumedAt = now
			t.ResumeCount++
			t.ClosedAt = time.Time{}
		}
		t.Status, t.UpdatedAt = state.TaskStatusActive, now
		for i, b := range blocks {
			if reg.Agents[b.ID] != nil {
				return fmt.Errorf("pane %s already registered", b.ID)
			}
			p := plan.panes[i].TaskPane
			p.BlockID, p.Closed = b.ID, false
			if !plan.panes[i].resumed {
				p.StartedAt = now
			}
			t.UpsertPane(p)
			reg.Agents[b.ID] = agentFor(t, p, now)
		}
		reg.Tasks[t.ID] = t
		return nil
	})
}
