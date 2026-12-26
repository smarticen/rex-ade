package mailbox

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
)

type Message = state.Message
type DeliveryResult struct {
	Message   Message
	Delivered bool
	Steered   bool
	Reason    string
}

// Transport is the small subset of Rex needed by the mailbox.
type Transport interface {
	ListBlocks(sessionID, windowID string) ([]rex.Block, error)
	GetBlock(blockID string) (rex.Block, error)
	SendText(blockID, text string, submit bool) error
}

type Manager struct {
	Client       Transport
	Wait         time.Duration // Budget shared by all recipients of a send. Zero means try once.
	pollInterval time.Duration
	Paths        config.Paths
	Registry     *config.HarnessRegistry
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
	registry, err := state.Snapshot(manager.Paths.StateDir)
	if err != nil {
		return rex.Block{}, err
	}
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

// Old registries may predate task IDs. When both bindings exist, a matching
// pane ID alone does not grant access to a different task's messages.
func belongsToTask(msg Message, agent *state.Agent) bool {
	key := agent.TaskKey()
	return msg.TaskID == "" || key == "" || msg.TaskID == key
}

func checkTask(msg Message, agent *state.Agent) error {
	if !belongsToTask(msg, agent) {
		return fmt.Errorf("message %s belongs to a different task", msg.ID)
	}
	return nil
}

func (manager *Manager) enqueue(msg Message) (Message, bool, error) {
	if strings.TrimSpace(msg.Body) == "" || strings.IndexFunc(msg.Body, unicode.IsControl) >= 0 {
		return Message{}, false, fmt.Errorf("message must be a single printable line")
	}
	mode := strings.ToLower(strings.TrimSpace(msg.Mode))
	if mode != "" && mode != "auto" && mode != "steer" && mode != "queue" {
		return Message{}, false, fmt.Errorf("invalid delivery mode %q (expected auto, steer, or queue)", msg.Mode)
	}
	msg.Mode = mode
	registry, err := state.Open(manager.Paths.StateDir)
	if err != nil {
		return Message{}, false, err
	}
	defer registry.Close()
	target := registry.Agents[msg.ToBlock]
	if target == nil || target.Released {
		return Message{}, false, fmt.Errorf("unmanaged recipient")
	}
	if msg.InReplyTo != "" && !belongsToTask(msg, target) {
		return Message{}, false, fmt.Errorf("invalid reply route")
	}
	msg.ToAlias = target.Alias
	msg.TaskID = target.TaskKey()
	if sender := registry.Agents[msg.FromBlock]; sender.SameRoom(target) {
		msg.FromAlias = sender.Alias
	} else if sender != nil || msg.Group != "" || msg.ExpectReply || msg.InReplyTo != "" {
		return Message{}, false, fmt.Errorf("reply requires a managed sender in this task")
	} else {
		msg.FromAlias = "user"
		msg.FromBlock = ""
	}
	if msg.ID == "" {
		msg.ID = newMsgID()
	} else if len(msg.ID) > 128 || strings.IndexFunc(msg.ID, func(char rune) bool {
		return !unicode.IsLetter(char) && !unicode.IsDigit(char) && !strings.ContainsRune("_.-", char)
	}) >= 0 {
		return Message{}, false, fmt.Errorf("invalid message ID")
	}
	for _, old := range registry.Messages {
		if old.ID == msg.ID {
			if !belongsToTask(old, target) || msg.ToBlock != old.ToBlock || msg.FromBlock != old.FromBlock || msg.Body != old.Body || msg.InReplyTo != old.InReplyTo || msg.ExpectReply != old.ExpectReply || msg.Mode != old.Mode || msg.Group != old.Group {
				return Message{}, false, fmt.Errorf("message ID conflict")
			}
			return old, false, nil
		}
	}
	msg.CreatedAt = time.Now().UTC()
	msg.Status = "queued"
	registry.Messages = append(registry.Messages, msg)
	if err := registry.Save(); err != nil {
		return Message{}, false, err
	}
	return msg, true, nil
}

func (manager *Manager) Send(msg Message) (DeliveryResult, error) {
	saved, fresh, err := manager.enqueue(msg)
	if err != nil || !fresh {
		return result(saved, false), err
	}
	return manager.deliver(saved)
}

func (manager *Manager) LookupDelivered(id string) (Message, error) {
	registry, err := state.Snapshot(manager.Paths.StateDir)
	if err != nil {
		return Message{}, err
	}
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
		TaskID:    orig.TaskID,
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
