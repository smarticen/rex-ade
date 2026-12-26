package mailbox

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
)

const DefaultWait = 90 * time.Second

// Delivery is a two-phase operation. The durable uncertain head is both a FIFO
// barrier and a crash marker. Never hold registry.lock during a Rex command.
type attempt struct {
	submitted string
	steered   bool
	retry     bool
}

// claim checks the current binding and queue head again *after* probing Rex.
// Only a newly observed turn can release a previous idle submission.
func (m *Manager) claim(ctx context.Context, block rex.Block, expected Message) (Message, attempt, error) {
	reg, err := state.OpenContext(ctx, m.Paths.StateDir)
	if err != nil {
		return Message{}, attempt{}, err
	}
	defer reg.Close()
	if err := ctx.Err(); err != nil {
		return Message{}, attempt{}, err
	}
	target := reg.Agents[block.ID]
	head := reg.Pending(block.ID)
	if !target.Matches(block) || head == nil || head.Status != "queued" || head.ID != expected.ID {
		return Message{}, attempt{retry: head != nil && head.Status == "queued"}, nil
	}
	if err := checkTask(*head, target); err != nil {
		return Message{}, attempt{}, err
	}
	var steer bool
	switch block.ProgramStatus {
	case rex.StatusWorking, rex.StatusBlocked:
		if target.Awaiting {
			target.Awaiting = false
			if err := reg.Save(); err != nil {
				return Message{}, attempt{}, err
			}
		}
		if block.ProgramStatus == rex.StatusBlocked || !m.canSteer(target, *head) {
			return Message{}, attempt{retry: true}, nil
		}
		steer = true
	case rex.StatusIdle, rex.StatusDone:
		if target.Awaiting {
			stamp := target.SubmittedAt
			if stamp.IsZero() {
				for _, previous := range slices.Backward(reg.Messages) {

					if previous.ToBlock == block.ID && previous.Status == "submitted" {
						stamp = previous.CreatedAt
						break
					}
				}
			}
			if stamp.IsZero() || !block.StatusTime.After(stamp) {
				return Message{}, attempt{retry: true}, nil
			}
		}
	default:
		return Message{}, attempt{retry: true}, nil
	}
	// This is the cancellation boundary. Once claimed, complete both paste
	// and Enter, then record the actual outcome even if the watcher exits.
	if err := ctx.Err(); err != nil {
		return Message{}, attempt{}, err
	}
	head.Status = "uncertain"
	if err := reg.Save(); err != nil {
		return Message{}, attempt{}, err
	}
	return *head, attempt{steered: steer}, nil
}

func (m *Manager) tryRecipient(id string) (func(), bool, error) {
	name := fmt.Sprintf("delivery-%x", sha256.Sum256([]byte(id)))
	return state.TryLockOperation(m.Paths.StateDir, name)
}

// A sender may advance earlier FIFO entries only while its own message is
// still queued. A watcher or a manual receiver may already have claimed it.
func stillQueued(reg *state.Registry, block, messageID string) bool {
	for i := len(reg.Messages) - 1; i >= 0; i-- {
		msg := &reg.Messages[i]
		if msg.ID == messageID {
			return msg.ToBlock == block && msg.Status == "queued"
		}
	}
	return false
}

func (m *Manager) advance(ctx context.Context, id, throughID string) (attempt, error) {
	unlock, ok, err := m.tryRecipient(id)
	if err != nil || !ok {
		return attempt{retry: err == nil}, err
	}
	defer unlock()
	snap, err := state.Snapshot(m.Paths.StateDir)
	if err != nil {
		return attempt{}, err
	}
	target, head := snap.Agents[id], snap.Pending(id)
	if target == nil || target.Released || head == nil || head.Status != "queued" {
		return attempt{}, nil
	}
	if throughID != "" && head.ID != throughID && !stillQueued(snap, id, throughID) {
		return attempt{}, nil
	}
	if err := checkTask(*head, target); err != nil {
		return attempt{}, err
	}
	// Bind cancellation to the read-only probe. Submission uses the original
	// transport so stopping a watch cannot leave a pasted draft without Enter.
	probe := m.Client
	if cli, ok := probe.(*rex.CLIClient); ok && ctx.Done() != nil {
		probe = cli.WithContext(ctx)
	}
	block, err := probe.GetBlock(id)
	if ctx.Err() != nil {
		return attempt{}, ctx.Err()
	}
	if err != nil {
		return attempt{}, fmt.Errorf("message %s queued: %w", head.ID, err)
	}
	if !target.Matches(block) {
		return attempt{}, nil
	}
	msg, a, err := m.claim(ctx, block, *head)
	if err != nil || msg.ID == "" {
		return a, err
	}
	body := FormatWireMessage(msg)
	var submitted time.Time
	if timed, ok := m.Client.(interface {
		SubmitText(string, string) (time.Time, error)
	}); ok {
		submitted, err = timed.SubmitText(id, body)
	} else {
		submitted = time.Now().UTC()
		err = m.Client.SendText(id, body, true)
	}
	if err != nil {
		return attempt{}, fmt.Errorf("message %s uncertain: %w", msg.ID, err)
	}
	err = state.Update(m.Paths.StateDir, func(reg *state.Registry) error {
		pending := reg.Pending(id)
		if pending == nil || pending.ID != msg.ID || pending.Status != "uncertain" {
			return fmt.Errorf("queue head changed during delivery")
		}
		pending.Status = "submitted"
		if current := reg.Agents[id]; current.Matches(block) && belongsToTask(msg, current) {
			current.Awaiting = !a.steered
			current.SubmittedAt = submitted
			// If the local clock moved back, Enter may predate the idle
			// snapshot we just consumed. Never use that same snapshot twice.
			if current.Awaiting && block.StatusTime.After(submitted) {
				current.SubmittedAt = block.StatusTime
			}
		}
		next := reg.Pending(id)
		a.retry = next != nil && next.Status == "queued"
		return nil
	})
	if err != nil {
		return attempt{}, fmt.Errorf("message %s uncertain: %w", msg.ID, err)
	}
	a.submitted = msg.ID
	return a, nil
}

// Flush attempts exactly the front message. A caller cannot supply a status
// that would override a blocked, unknown or moved pane.
func (m *Manager) Flush(id string) (int, error) {
	a, err := m.advance(context.Background(), id, "")
	if a.submitted != "" {
		return 1, err
	}
	return 0, err
}

func (m *Manager) Drain(id string) (bool, error) {
	a, err := m.advance(context.Background(), id, "")
	return a.retry, err
}

func (m *Manager) deliver(msg Message) (DeliveryResult, error) {
	steered, err := m.runQueue([]Message{msg})
	// Another sender, a manual resolution or a failed paste can change the
	// state while this command is waiting. Report the committed value.
	snap, lookupErr := state.Snapshot(m.Paths.StateDir)
	if lookupErr != nil && err == nil {
		err = lookupErr
	}
	if snap != nil {
		for _, saved := range snap.Messages {
			if saved.ID == msg.ID {
				msg = saved
				break
			}
		}
	}
	return result(msg, steered), err
}

// runQueue uses one retry budget for all participants. Only messages that
// still need an attempt are polled. The caller owns the entire lifetime.
func (m *Manager) runQueue(msgs []Message) (bool, error) {
	deadline := time.Now().Add(m.Wait)
	interval := m.pollInterval
	if interval <= 0 {
		interval = 350 * time.Millisecond
	}
	var failures []string
	steered := false
	for len(msgs) > 0 {
		remaining := msgs[:0]
		for _, msg := range msgs {
			a, err := m.advance(context.Background(), msg.ToBlock, msg.ID)
			switch {
			case err != nil:
				failures = append(failures, err.Error())
			case a.submitted == msg.ID:
				steered = a.steered
			case a.retry:
				remaining = append(remaining, msg)
			}
		}
		msgs = remaining
		if len(msgs) == 0 || m.Wait <= 0 || time.Until(deadline) <= interval {
			break
		}
		time.Sleep(interval)
		if m.pollInterval == 0 && interval < 2*time.Second {
			interval += 250 * time.Millisecond
		}
	}
	if len(failures) > 0 {
		return steered, fmt.Errorf("%s", strings.Join(failures, ", "))
	}
	return steered, nil
}
