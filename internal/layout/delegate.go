package layout

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/terminal"
)

func workerCommand(harness string, base []string, role, assignment string) ([]string, error) {
	if len(base) == 0 {
		return nil, fmt.Errorf("empty worker command")
	}
	binary, err := os.Executable()
	if err != nil {
		return nil, err
	}
	prompt := fmt.Sprintf("Your role: %s. Work only on this assignment. Do not delegate. Return a concise final report with changes, file paths, checks and blockers. Assignment: %s", role, assignment)
	command := []string{binary, "_worker", base[0]}
	switch harness {
	case "codex":
		command = append(command, "exec")
	case "claude", "pi":
		command = append(command, "-p")
	default:
		return nil, fmt.Errorf("no single-turn adapter for %s", harness)
	}
	command = append(command, base[1:]...)
	return append(command, prompt), nil
}

func (scheduler *Scheduler) Delegate(parent, member, assignment string, wait func(string) error) (string, error) {
	if parent == "" || strings.TrimSpace(assignment) == "" {
		return "", fmt.Errorf("lead and assignment required")
	}
	registry, err := state.Snapshot(scheduler.Paths.StateDir)
	if err != nil {
		return "", err
	}
	lead := registry.Agents[parent]
	if lead == nil || !lead.Lead || !lead.Manual || lead.Released {
		return "", fmt.Errorf("only an active manual lead may delegate")
	}
	record, err := scheduler.Paths.RegisterProject(lead.Root)
	if err != nil {
		return "", err
	}
	worker, err := scheduler.SpawnMember(record, SpawnOptions{SessionID: lead.Session, WindowID: lead.Window, TaskSlug: lead.Task, Member: member, Parent: parent, Assignment: assignment})
	if err != nil {
		return "", err
	}
	waitErr := wait(worker.Block.ID)
	registry, err = state.Snapshot(scheduler.Paths.StateDir)
	if err != nil {
		return "", err
	}
	result := registry.Agents[worker.Block.ID]
	if result == nil || result.Parent != parent {
		return "", fmt.Errorf("worker identity changed")
	}
	switch result.Phase {
	case "completed":
		return result.Result, nil
	case "failed":
		return "", fmt.Errorf("%s failed: %s", result.Alias, result.Result)
	}
	if waitErr != nil {
		return "", fmt.Errorf("worker %s returned no report: %w", worker.Block.ID, waitErr)
	}
	return "", fmt.Errorf("worker exited without report")
}

func RunWorker(root, id string, command []string) error {
	// Rex may start the child before the spawning process commits the pane.
	// Wait for that layout operation, then release before running the agent.
	unlock, err := state.LockOperation(root, "layout")
	if err != nil {
		return err
	}
	registry, err := state.Snapshot(root)
	unlock()
	if err != nil {
		return err
	}
	agent := registry.Agents[id]
	if agent == nil || agent.Parent == "" || agent.Phase != "working" || agent.Released || len(command) < 2 {
		return fmt.Errorf("no active assignment")
	}
	var output bytes.Buffer
	child := exec.Command(command[0], command[1:]...)
	child.Stdout = io.MultiWriter(os.Stdout, &output)
	child.Stderr = os.Stderr
	runErr := child.Run()
	report := strings.TrimSpace(terminal.PlainText(output.String()))
	phase := "completed"
	if runErr == nil && report == "" {
		runErr = fmt.Errorf("empty worker report")
	}
	if runErr != nil {
		phase = "failed"
		report = runErr.Error() + " " + report
	}
	registry, err = state.Open(root)
	if err != nil {
		return err
	}
	defer registry.Close()
	current := registry.Agents[id]
	if current == nil || current.Parent != agent.Parent {
		return fmt.Errorf("worker identity changed")
	}
	if err := registry.FinishTurn(current, phase, report); err != nil {
		return err
	}
	current.Released = true
	if err := registry.Save(); err != nil {
		return err
	}
	return runErr
}
