package mailbox

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
	"strings"
	"time"
	"unicode"
)

type Message = state.Message
type DeliveryResult struct {
	Message   Message
	Delivered bool
	Steered   bool
	Reason    string
}
type Manager struct {
	Client   rex.Client
	Paths    config.Paths
	Registry *config.HarnessRegistry
}

func (manager *Manager) canSteer(target *state.Agent, msg Message) bool {
	if target == nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(msg.Mode)) {
	case "queue":
		return false
	case "steer":
		return true
	}
	if manager.Registry != nil {
		return manager.Registry.SupportsSteer(target.Harness)
	}
	switch strings.ToLower(strings.TrimSpace(target.Harness)) {
	case "codex", "claude", "claude-code", "claude_code", "pi":
		return true
	default:
		return false
	}
}

func (manager *Manager) ResolveAlias(session, window, alias string) (rex.Block, error) {
	registry, err := state.Open(manager.Paths.StateDir)
	if err != nil {
		return rex.Block{}, err
	}
	defer registry.Close()
	if session == "" || window == "" {
		return rex.Block{}, fmt.Errorf("session and task window required")
	}
	target := "@" + strings.TrimPrefix(alias, "@")
	var match rex.Block
	for _, agent := range registry.Agents {
		if agent.Session != session || agent.Window != window || agent.Released || !strings.EqualFold(agent.Alias, target) {
			continue
		}
		block, err := manager.Client.GetBlock(agent.Block)
		if err != nil || !agent.Matches(block) {
			continue
		}
		if match.ID != "" {
			return rex.Block{}, fmt.Errorf("ambiguous alias %s", target)
		}
		match = block
	}
	if match.ID == "" {
		return match, fmt.Errorf("managed agent %s not found in task", target)
	}
	return match, nil
}
func result(msg Message, steered bool) DeliveryResult {
	return DeliveryResult{Message: msg, Delivered: msg.Status == "submitted", Steered: steered, Reason: msg.Status}
}
func (manager *Manager) Send(msg Message) (DeliveryResult, error) {
	if strings.TrimSpace(msg.Body) == "" || strings.IndexFunc(msg.Body, unicode.IsControl) >= 0 {
		return DeliveryResult{}, fmt.Errorf("message must be a single printable line")
	}
	mode := strings.ToLower(strings.TrimSpace(msg.Mode))
	if mode != "" && mode != "auto" && mode != "steer" && mode != "queue" {
		return DeliveryResult{}, fmt.Errorf("invalid delivery mode %q (expected auto, steer, or queue)", msg.Mode)
	}
	msg.Mode = mode
	registry, err := state.Open(manager.Paths.StateDir)
	if err != nil {
		return DeliveryResult{}, err
	}
	locked := true
	defer func() {
		if locked {
			registry.Close()
		}
	}()
	target := registry.Agents[msg.ToBlock]
	if target == nil || target.Released {
		return DeliveryResult{}, fmt.Errorf("unmanaged recipient")
	}
	msg.ToAlias = target.Alias
	if msg.TaskID == "" {
		if target.TaskID != "" {
			msg.TaskID = target.TaskID
		} else {
			msg.TaskID = target.Task
		}
	}
	if sender := registry.Agents[msg.FromBlock]; sender != nil && !sender.Released && sender.Window == target.Window && sender.Session == target.Session {
		msg.FromAlias = sender.Alias
	} else if sender != nil || msg.Group != "" || msg.ExpectReply || msg.InReplyTo != "" {
		return DeliveryResult{}, fmt.Errorf("reply requires a managed sender in this task")
	} else {
		msg.FromAlias = "user"
		msg.FromBlock = ""
	}
	if msg.ID == "" {
		msg.ID = newMsgID()
	} else if len(msg.ID) > 128 || strings.IndexFunc(msg.ID, func(char rune) bool {
		return !unicode.IsLetter(char) && !unicode.IsDigit(char) && !strings.ContainsRune("_.-", char)
	}) >= 0 {
		return DeliveryResult{}, fmt.Errorf("invalid message ID")
	}
	for _, old := range registry.Messages {
		if old.ID == msg.ID {
			if msg.ToBlock != old.ToBlock || msg.FromBlock != old.FromBlock || msg.Body != old.Body || msg.InReplyTo != old.InReplyTo || msg.ExpectReply != old.ExpectReply {
				return DeliveryResult{}, fmt.Errorf("message ID conflict")
			}
			return result(old, false), nil
		}
	}
	msg.CreatedAt = time.Now().UTC()
	msg.Status = "queued"
	registry.Messages = append(registry.Messages, msg)
	if err := registry.Save(); err != nil {
		return DeliveryResult{}, err
	}
	_, steered, err := manager.dispatch(registry, target)
	if next := registry.Pending(target.Block); err == nil && next != nil && next.Status == "queued" {
		registry.Close()
		locked = false
		err = manager.schedule(target)
		if err == nil {
			if submitted, lookupErr := manager.LookupDelivered(msg.ID); lookupErr == nil {
				return result(submitted, false), nil
			}
		}
	}
	return result(registry.Messages[len(registry.Messages)-1], steered), err
}
func (manager *Manager) Flush(blockID string) (int, error) { return manager.Event(blockID, "") }
func (manager *Manager) Event(blockID string, event rex.ProgramStatus) (int, error) {
	registry, err := state.Open(manager.Paths.StateDir)
	if err != nil {
		return 0, err
	}
	defer registry.Close()
	target := registry.Agents[blockID]
	if target == nil || target.Released {
		return 0, nil
	}
	if event == rex.StatusBlocked {
		if target.Awaiting {
			target.Awaiting = false
			return 0, registry.Save()
		}
		return 0, nil
	}
	if event == rex.StatusWorking {
		dirty := false
		if target.Awaiting {
			target.Awaiting = false
			dirty = true
		}
		pending := registry.Pending(blockID)
		if pending == nil || pending.Status != "queued" || !manager.canSteer(target, *pending) {
			if dirty {
				return 0, registry.Save()
			}
			return 0, nil
		}
		if dirty {
			if err := registry.Save(); err != nil {
				return 0, err
			}
		}
		n, _, err := manager.dispatch(registry, target)
		return n, err
	}
	n, _, err := manager.dispatch(registry, target)
	return n, err
}
func (manager *Manager) dispatch(registry *state.Registry, target *state.Agent) (int, bool, error) {
	msg := registry.Pending(target.Block)
	if msg == nil || msg.Status != "queued" {
		return 0, false, nil
	}
	block, err := manager.Client.GetBlock(target.Block)
	if err != nil || !target.Matches(block) {
		return 0, false, nil
	}
	steering := false
	switch block.ProgramStatus {
	case rex.StatusWorking:
		if !manager.canSteer(target, *msg) {
			return 0, false, nil
		}
		steering = true
	case rex.StatusIdle, rex.StatusDone:
		if target.Awaiting && target.SubmittedAt.IsZero() {
			for index := len(registry.Messages) - 1; index >= 0; index-- {
				previous := registry.Messages[index]
				if previous.ToBlock == target.Block && previous.Status == "submitted" {
					target.SubmittedAt = previous.CreatedAt
					break
				}
			}
		}
		if target.Awaiting && (target.SubmittedAt.IsZero() || !block.StatusTime.After(target.SubmittedAt)) {
			return 0, false, nil
		}
	default:
		// Never inject into blocked approval prompts or unknown states.
		return 0, false, nil
	}
	msg.Status = "uncertain"
	if err := registry.Save(); err != nil {
		return 0, false, err
	}
	if err := manager.Client.SendText(block.ID, FormatWireMessage(*msg), true); err != nil {
		return 0, false, fmt.Errorf("message %s uncertain: %w", msg.ID, err)
	}
	msg.Status = "submitted"
	// When steering mid-turn, the target is already working and may not emit another
	// working transition before completing, so do not gate subsequent steers on Awaiting.
	target.Awaiting = !steering
	target.SubmittedAt = time.Now().UTC()
	if err := registry.Save(); err != nil {
		return 0, steering, fmt.Errorf("message %s uncertain: %w", msg.ID, err)
	}
	return 1, steering, nil
}
func (manager *Manager) LookupDelivered(id string) (Message, error) {
	registry, err := state.Open(manager.Paths.StateDir)
	if err != nil {
		return Message{}, err
	}
	defer registry.Close()
	for _, msg := range registry.Messages {
		if msg.ID == id && msg.Status == "submitted" {
			return msg, nil
		}
	}
	return Message{}, fmt.Errorf("submitted message %q not found", id)
}

// Reply routes a response directly back to the original sender's block ID.
func (m *Manager) Reply(origMsgID, fromBlock, fromAlias, body string) (DeliveryResult, error) {
	return m.ReplyWithMode(origMsgID, fromBlock, fromAlias, body, "")
}

// ReplyWithMode routes a response back to the original sender with an explicit delivery mode ("", "auto", "steer", "queue").
func (m *Manager) ReplyWithMode(origMsgID, fromBlock, fromAlias, body, mode string) (DeliveryResult, error) {
	orig, err := m.LookupDelivered(origMsgID)
	if err != nil {
		return DeliveryResult{}, err
	}
	if orig.ToBlock != fromBlock || orig.FromBlock == "" {
		return DeliveryResult{}, fmt.Errorf("invalid reply route")
	}
	reply := Message{
		FromBlock: fromBlock,
		FromAlias: fromAlias,
		ToBlock:   orig.FromBlock,
		ToAlias:   orig.FromAlias,
		Body:      body,
		InReplyTo: orig.ID,
		Mode:      mode,
	}
	return m.Send(reply)
}

// FormatWireMessage renders a concise, machine-parseable header + body injected into the target agent's terminal.
func FormatWireMessage(msg Message) string {
	from := msg.FromAlias
	if from == "" {
		from = msg.FromBlock
	}
	if msg.Group != "" {
		return fmt.Sprintf("[rex-ade group=%s from=%s] %s", msg.Group, from, msg.Body)
	}
	if msg.InReplyTo != "" {
		return fmt.Sprintf("[rex-ade reply=%s from=%s] %s", msg.InReplyTo, from, msg.Body)
	}
	if msg.ExpectReply {
		return fmt.Sprintf("[rex-ade msg=%s from=%s reply_cmd=\"rex-ade reply %s <text>\"] %s", msg.ID, from, msg.ID, msg.Body)
	}
	return fmt.Sprintf("[rex-ade msg=%s from=%s] %s", msg.ID, from, msg.Body)
}

func newMsgID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return "m_" + hex.EncodeToString(b[:])
}
