package state

import (
	"encoding/json"
	"fmt"
	"github.com/gofrs/flock"
	"github.com/smarticen/rex-ade/internal/rex"
	"os"
	"path/filepath"
	"time"
)

type Agent struct {
	SubmittedAt                                                            time.Time
	Parent, Assignment                                                     string
	Block, Session, Window, Project, Root, Task, Alias, Lifecycle, Harness string
	BoardBlock                                                             string `json:"BoardBlock,omitempty"`
	BoardRatio                                                             int    `json:"BoardRatio,omitempty"`
	Lead, Manual, Released, Awaiting                                       bool
	Phase, Result                                                          string
	Updated                                                                time.Time
}

func (agent *Agent) Matches(block rex.Block) bool {
	return agent != nil && !agent.Released && agent.Block != "" && agent.Block == block.ID && agent.Window == block.WindowID && agent.Session == block.SessionID && agent.Alias == block.Label
}
func (agent *Agent) Transition(phase, result string) error {
	if agent.Released || agent.Phase == "completed" || agent.Phase == "failed" {
		return fmt.Errorf("assignment already closed")
	}
	switch phase {
	case "accepted":
		if agent.Phase != "ready" {
			return fmt.Errorf("assignment already accepted")
		}
	case "working":
	case "blocked", "completed", "failed":
		if result == "" {
			return fmt.Errorf("reason or result required")
		}
	default:
		return fmt.Errorf("invalid phase %q", phase)
	}
	agent.Phase, agent.Result, agent.Updated = phase, result, time.Now().UTC()
	return nil
}

type Message struct {
	Group                                                               string
	ID, FromBlock, FromAlias, ToBlock, ToAlias, Body, InReplyTo, Status string
	ExpectReply                                                         bool
	CreatedAt                                                           time.Time
}
type Registry struct {
	Agents   map[string]*Agent
	Sessions map[string]string
	Messages []Message
	Results  []Agent
	path     string
	lock     *flock.Flock
}

func (registry *Registry) FinishTurn(agent *Agent, phase, detail string) error {
	if phase == "accepted" && agent.Lifecycle == "teammate" && (agent.Phase == "completed" || agent.Phase == "failed") {
		agent.Phase = "ready"
	}
	if err := agent.Transition(phase, detail); err != nil {
		return err
	}
	if phase == "completed" || phase == "failed" {
		registry.Results = append(registry.Results, *agent)
	}
	return nil
}
func (registry *Registry) Pending(id string) *Message {
	for index := range registry.Messages {
		msg := &registry.Messages[index]
		if msg.ToBlock == id && msg.Status != "submitted" && msg.Status != "cancelled" {
			return msg
		}
	}
	return nil
}
func Open(root string) (*Registry, error) {
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	registry := &Registry{Agents: map[string]*Agent{}, Sessions: map[string]string{}, path: filepath.Join(root, "registry.json"), lock: flock.New(filepath.Join(root, "registry.lock"))}
	if err := registry.lock.Lock(); err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(registry.path)
	if os.IsNotExist(err) {
		return registry, nil
	}
	if err == nil {
		err = json.Unmarshal(raw, registry)
	}
	if err == nil && (registry.Agents == nil || registry.Sessions == nil) {
		err = fmt.Errorf("invalid registry")
	}
	for id, agent := range registry.Agents {
		if agent == nil || id != agent.Block || id == "" || agent.Window == "" || agent.Session == "" || agent.Alias == "" {
			err = fmt.Errorf("invalid agent record %q", id)
		}
	}
	if err != nil {
		registry.Close()
		return nil, err
	}
	return registry, nil
}
func (registry *Registry) Close()      { registry.lock.Unlock() }
func (registry *Registry) Save() error { return Write(registry.path, registry) }
func Write(path string, value any) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".ade-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	err = json.NewEncoder(file).Encode(value)
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(file.Name(), path)
}
