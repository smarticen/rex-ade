package mailbox

import (
	"fmt"
	"strings"
	"time"

	"github.com/smarticen/rex-ade/internal/state"
)

// Manual acknowledgments must not race Enter. A successful ready or complete
// would otherwise be overwritten when the sender commits its submission.
func (m *Manager) updateRecipient(id string, fn func(*state.Registry) error) error {
	unlock, ok, err := m.tryRecipient(id)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("delivery still in progress for %s, retry shortly", id)
	}
	defer unlock()
	return state.Update(m.Paths.StateDir, fn)
}

// Resolve records a manual decision about a previous submission.
func (m *Manager) Resolve(id, status string) error {
	if id == "" || (status != "submitted" && status != "cancelled") {
		return fmt.Errorf("resolve <id> submitted|cancelled")
	}
	snap, err := state.Snapshot(m.Paths.StateDir)
	if err != nil {
		return err
	}
	var recipient string
	for _, msg := range snap.Messages {
		if msg.ID == id {
			recipient = msg.ToBlock
			break
		}
	}
	if recipient == "" {
		return fmt.Errorf("unknown message %q", id)
	}
	return m.updateRecipient(recipient, func(reg *state.Registry) error {
		for i := range reg.Messages {
			message := &reg.Messages[i]
			if message.ID != id || message.ToBlock != recipient {
				continue
			}
			if message.Status != "uncertain" && !(message.Status == "queued" && status == "cancelled") {
				break
			}
			if status == "submitted" {
				agent := reg.Agents[recipient]
				if agent == nil {
					return fmt.Errorf("unknown message recipient")
				}
				if err := checkTask(*message, agent); err != nil {
					return err
				}
				agent.Awaiting = true
				agent.SubmittedAt = time.Now().UTC()
			}
			message.Status = status
			return nil
		}
		return fmt.Errorf("no matching pending message")
	})
}

func (m *Manager) FinishTurn(block, phase, detail string) error {
	return m.updateRecipient(block, func(reg *state.Registry) error {
		agent := reg.Agents[block]
		if agent == nil || agent.Released {
			return fmt.Errorf("active managed pane required")
		}
		if phase != "ready" {
			if err := reg.FinishTurn(agent, phase, strings.TrimSpace(detail)); err != nil {
				return err
			}
		}
		agent.Awaiting = false
		return nil
	})
}

// Receive and Listen share a single atomic claim. A sender that has already
// begun a terminal paste owns the head until the final state is known.
func (m *Manager) Receive(block string) (Message, error) {
	reg, err := state.Open(m.Paths.StateDir)
	if err != nil {
		return Message{}, err
	}
	defer reg.Close()
	agent := reg.Agents[block]
	if agent == nil || agent.Released {
		return Message{}, fmt.Errorf("active managed pane required")
	}
	msg := reg.Pending(block)
	if msg == nil {
		return Message{}, nil
	}
	if msg.Status != "queued" {
		return Message{}, fmt.Errorf("uncertain message %s", msg.ID)
	}
	if err := checkTask(*msg, agent); err != nil {
		return Message{}, err
	}
	msg.Status = "submitted"
	agent.Awaiting = false
	if err := reg.Save(); err != nil {
		return Message{}, err
	}
	return *msg, nil
}
