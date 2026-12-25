package mailbox

import (
	"fmt"
	"github.com/fsnotify/fsnotify"
	"github.com/smarticen/rex-ade/internal/state"
	"strings"
	"time"
)

func (manager *Manager) Room(id string) ([]string, []Message, error) {
	registry, err := state.Open(manager.Paths.StateDir)
	if err != nil {
		return nil, nil, err
	}
	defer registry.Close()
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
		if !peer.Matches(block) || peer.Session != agent.Session || peer.Window != agent.Window || peer.Task != agent.Task || peer.Project != agent.Project {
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
	agentTaskID := agent.TaskID
	if agentTaskID == "" {
		agentTaskID = agent.Task
	}
	for _, message := range registry.Messages {
		sender := registry.Agents[message.FromBlock]
		msgTaskID := message.TaskID
		if msgTaskID == "" && sender != nil {
			if sender.TaskID != "" {
				msgTaskID = sender.TaskID
			} else {
				msgTaskID = sender.Task
			}
		}
		sameTask := agentTaskID != "" && msgTaskID != "" && msgTaskID == agentTaskID
		sameWindow := sender != nil && sender.Session == agent.Session && sender.Window == agent.Window && sender.Project == agent.Project && sender.Task == agent.Task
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
	recipients, _, err := manager.Room(id)
	if err != nil {
		return err
	}
	if len(recipients) == 0 {
		return fmt.Errorf("no other teammates in this tab")
	}
	group := newMsgID()
	var failures []string
	for _, peer := range recipients {
		if _, err := manager.Send(Message{FromBlock: id, ToBlock: peer, Body: body, Group: group, Mode: mode}); err != nil {
			failures = append(failures, err.Error())
		}
	}
	if len(failures) > 0 {
		return fmt.Errorf("group delivery: %s", strings.Join(failures, ", "))
	}
	return nil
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
		registry, err := state.Open(manager.Paths.StateDir)
		if err != nil {
			return Message{}, err
		}
		agent := registry.Agents[id]
		if agent == nil || agent.Released {
			registry.Close()
			return Message{}, fmt.Errorf("managed pane required")
		}
		if pending := registry.Pending(id); pending != nil {
			if pending.Status != "queued" {
				registry.Close()
				return Message{}, fmt.Errorf("uncertain message %s", pending.ID)
			}
			pending.Status = "submitted"
			agent.Awaiting = false
			err = registry.Save()
			registry.Close()
			return *pending, err
		}
		registry.Close()
		select {
		case <-timer.C:
			return Message{}, nil
		case err := <-watcher.Errors:
			return Message{}, err
		case <-watcher.Events:
		}
	}
}
