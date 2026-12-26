package mailbox

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/smarticen/rex-ade/internal/state"
)

func (manager *Manager) Room(id string) ([]string, []Message, error) {
	registry, err := state.Snapshot(manager.Paths.StateDir)
	if err != nil {
		return nil, nil, err
	}
	agent := registry.Agents[id]
	if agent == nil || agent.Released {
		return nil, nil, fmt.Errorf("managed pane required")
	}
	live, err := manager.Client.ListBlocks(agent.Session, agent.Window)
	if err != nil {
		return nil, nil, err
	}
	var recipients []string
	found := false
	for _, block := range live {
		peer := registry.Agents[block.ID]
		if !peer.Matches(block) || !peer.SameRoom(agent) {
			continue
		}
		if block.ID == id {
			found = true
		} else if peer.Lifecycle == "teammate" {
			recipients = append(recipients, block.ID)
		}
	}
	if !found {
		return nil, nil, fmt.Errorf("pane identity changed")
	}
	var messages []Message
	seen := map[string]bool{}
	agentTaskID := agent.TaskKey()
	for _, message := range registry.Messages {
		if !belongsToTask(message, agent) {
			continue
		}
		sender := registry.Agents[message.FromBlock]
		msgTaskID := message.TaskID
		if msgTaskID == "" {
			msgTaskID = sender.TaskKey()
		}
		sameTask := agentTaskID != "" && msgTaskID != "" && msgTaskID == agentTaskID
		sameWindow := sender != nil && sender.Session == agent.Session && sender.Window == agent.Window && sender.Project == agent.Project && sender.TaskKey() == agentTaskID
		if message.Group != "" && (sameTask || sameWindow) {
			if !seen[message.Group] {
				seen[message.Group] = true
				message.ToAlias = "@all"
				messages = append(messages, message)
			}
		} else if message.FromBlock == id || message.ToBlock == id || (sameTask && (strings.EqualFold(message.FromAlias, agent.Alias) || strings.EqualFold(message.ToAlias, agent.Alias))) {
			messages = append(messages, message)
		}
	}
	return recipients, messages, nil
}

func (manager *Manager) Say(id, body string) error {
	return manager.SayWithMode(id, body, "")
}

func (manager *Manager) SayWithMode(id, body, mode string) error {
	_, err := manager.Broadcast(id, body, mode)
	return err
}

// Broadcast reports the committed state per peer, including queued messages
// when the shared wait budget expires and partial successes on a failed send.
func (manager *Manager) Broadcast(id, body, mode string) ([]Message, error) {
	recipients, _, err := manager.Room(id)
	if err != nil {
		return nil, err
	}
	if len(recipients) == 0 {
		return nil, fmt.Errorf("no other teammates in this tab")
	}
	group := newMsgID()
	var failures []string
	// Queue every recipient first. An approval prompt in one pane must never
	// postpone the first delivery attempt to the other teammates.
	var pending []Message
	for _, peer := range recipients {
		msg, fresh, err := manager.enqueue(Message{FromBlock: id, ToBlock: peer, Body: body, Group: group, Mode: mode})
		if err != nil {
			failures = append(failures, err.Error())
		} else if fresh {
			pending = append(pending, msg)
		}
	}
	if _, err := manager.runQueue(pending); err != nil {
		failures = append(failures, err.Error())
	}
	var results []Message
	snap, err := state.Snapshot(manager.Paths.StateDir)
	if err != nil {
		failures = append(failures, err.Error())
	} else {
		for _, msg := range snap.Messages {
			if msg.Group == group && msg.FromBlock == id {
				results = append(results, msg)
			}
		}
		sort.Slice(results, func(i, j int) bool { return results[i].ToAlias < results[j].ToAlias })
	}
	if len(failures) > 0 {
		return results, fmt.Errorf("group delivery: %s", strings.Join(failures, ", "))
	}
	return results, nil
}

func (manager *Manager) Listen(id string, timeout time.Duration) (Message, error) {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return Message{}, err
	}
	defer watcher.Close()
	if err := watcher.Add(manager.Paths.StateDir); err != nil {
		return Message{}, err
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		msg, err := manager.Receive(id)
		if err != nil || msg.ID != "" {
			return msg, err
		}
		for {
			select {
			case <-timer.C:
				return Message{}, nil
			case err := <-watcher.Errors:
				return Message{}, err
			case event, open := <-watcher.Events:
				if !open {
					return Message{}, fmt.Errorf("inbox watcher closed")
				}
				if filepath.Base(event.Name) != "registry.json" {
					continue
				}
			}
			break
		}
	}
}
