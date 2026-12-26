package rex

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
)

// The Rex server can have a different working directory and environment.
// Both tiles and layers must use the same config and conversation indexes.
// Never copy the caller's block, thread IDs or full process environment.
func launchEnv(extra map[string]string) map[string]string {
	env := make(map[string]string, len(extra)+7)
	for _, key := range []string{"REX_ADE_STATE_DIR", "REX_ADE_CONFIG_DIR", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "REX_BIN", "PATH", "NO_COLOR"} {
		value := os.Getenv(key)
		if value == "" {
			continue
		}
		if key != "PATH" && key != "NO_COLOR" && (key != "REX_BIN" || filepath.Base(value) != value) {
			if absolute, err := filepath.Abs(value); err == nil {
				value = absolute
			}
		}
		env[key] = value
	}
	maps.Copy(env, extra)
	return env
}

func (client *CLIClient) launch(req SplitRequest) (Block, error) {
	if !validID(req.SessionID) {
		return Block{}, fmt.Errorf("explicit session required")
	}
	env := launchEnv(req.Env)
	if err := validateLaunch(req.Label, req.Cwd, req.Command, env); err != nil {
		return Block{}, err
	}
	args := []string{"run"}
	if req.WindowID == "" {
		// window new labels the tab in the same request that creates it.
		args = []string{"window", "new", req.Label}
	}
	args = append(args, "--json", "-s", req.SessionID, "--cwd", req.Cwd, "--shell=none")
	ratioIdx := -1
	if req.WindowID != "" {
		direction := req.Direction
		switch direction {
		case "down":
			direction = "below"
		case "up":
			direction = "above"
		case "left", "right", "above", "below", "floating":
		default:
			return Block{}, fmt.Errorf("invalid split direction %q", direction)
		}
		if req.AnchorBlock != "" && !validID(req.AnchorBlock) {
			return Block{}, fmt.Errorf("invalid split anchor")
		}
		if req.Ratio < 0 || req.Ratio > 99 {
			return Block{}, fmt.Errorf("invalid split ratio %d", req.Ratio)
		}
		args = append(args, "-w", req.WindowID)
		if req.AnchorBlock != "" {
			args = append(args, "-b", req.AnchorBlock)
		}
		args = append(args, "--split", direction)
		if req.Ratio > 0 {
			ratioIdx = len(args)
			args = append(args, "--ratio", strconv.Itoa(req.Ratio))
		}
	}
	if req.WindowID != "" && req.Label != "" {
		args = append(args, "--label", req.Label)
	}
	if !req.Focus {
		args = append(args, "--focus=false")
	}
	for _, key := range slices.Sorted(maps.Keys(env)) {
		args = append(args, "--env", key+"="+env[key])
	}
	args = append(args, "--")
	args = append(args, req.Command...)
	raw, err := client.run("", args...)
	if err != nil && ratioIdx >= 0 && rejection(err) == "unknown flag --ratio" {
		retryArgs := make([]string, 0, len(args)-2)
		retryArgs = append(retryArgs, args[:ratioIdx]...)
		retryArgs = append(retryArgs, args[ratioIdx+2:]...)
		raw, err = client.run("", retryArgs...)
	}
	if err != nil {
		return Block{}, err
	}
	var created entry
	if err = json.Unmarshal(raw, &created); err != nil {
		return Block{}, err
	}
	if created.Blocks != nil {
		if len(created.Blocks) != 1 || !validID(created.Blocks[0]) || created.Block != "" && created.Block != created.Blocks[0] {
			return Block{}, fmt.Errorf("ambiguous Rex creation result")
		}
		created.Block = created.Blocks[0]
	}
	bid, blockOK := identity(created.Block, created.ID)
	sid, sessionOK := identity(created.Session, req.SessionID)
	wid, windowOK := identity(created.Window, req.WindowID)
	if !blockOK || !sessionOK || !windowOK {
		return Block{}, fmt.Errorf("unexpected Rex creation result")
	}
	return Block{SessionID: sid, WindowID: wid, ID: bid, Label: req.Label}, nil
}

func (client *CLIClient) CreateWindow(session, label, cwd string, command []string, env map[string]string) (Window, Block, error) {
	block, err := client.launch(SplitRequest{SessionID: session, Label: label, Cwd: cwd, Command: command, Env: env, Focus: true})
	if err != nil {
		return Window{}, Block{}, err
	}
	block.Label = "" // the pane label is set separately after identity validation
	return Window{SessionID: session, ID: block.WindowID, Label: label}, block, nil
}

func (client *CLIClient) SplitBlock(req SplitRequest) (Block, error) {
	if !validID(req.WindowID) {
		return Block{}, fmt.Errorf("explicit target window required")
	}
	return client.launch(req)
}

func (client *CLIClient) ResizePane(sessionID, direction, beforeBlockID, afterBlockID string, ratio float64) error {
	if !validID(sessionID) {
		return fmt.Errorf("explicit session required")
	}
	if !validID(beforeBlockID) || !validID(afterBlockID) {
		return fmt.Errorf("explicit before and after blocks required")
	}
	if beforeBlockID == afterBlockID {
		return fmt.Errorf("before and after blocks must differ")
	}
	if direction != "horizontal" && direction != "vertical" {
		return fmt.Errorf("invalid resize direction %q", direction)
	}
	if ratio <= 0 || ratio >= 1 {
		return fmt.Errorf("resize ratio must be between 0 and 1, got %v", ratio)
	}
	payload, err := json.Marshal(map[string]any{
		"session_id":      sessionID,
		"direction":       direction,
		"before_block_id": beforeBlockID,
		"after_block_id":  afterBlockID,
		"ratio":           ratio,
	})
	if err != nil {
		return err
	}
	_, err = client.run("", "api", "call", "-s", sessionID, "session.resize_pane", string(payload))
	return err
}

// FocusWindow selects a tab inside the specified session. Switching the
// desktop app to that session is a separate, optional client operation.
func (client *CLIClient) FocusWindow(sessionID, windowID string) error {
	if !validID(sessionID) || !validID(windowID) {
		return fmt.Errorf("explicit session and window required")
	}
	_, err := client.run("", "window", "focus", "-s", sessionID, windowID)
	return err
}

func (client *CLIClient) CloseWindow(id string) error {
	if !validID(id) {
		return fmt.Errorf("explicit window required")
	}
	_, err := client.run("", "window", "close", id)
	return err
}

func (client *CLIClient) CloseBlock(id string) error {
	if !validID(id) {
		return fmt.Errorf("explicit block required")
	}
	_, err := client.run("", "block", "close", id)
	return err
}

func (client *CLIClient) SetBlockLabel(id, label string) error {
	if !validID(id) || !validLabel(label) {
		return fmt.Errorf("explicit block and valid label required")
	}
	_, err := client.run("", "block", "rename", id, label)
	return err
}
