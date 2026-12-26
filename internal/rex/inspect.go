package rex

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Rex emits either an array or a named collection. A missing key or null
// is not evidence that a session or all its panes disappeared.
func rows[T any](raw []byte, key string, scope map[string]string) ([]T, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) > 0 && raw[0] == '{' {
		var envelope map[string]json.RawMessage
		if err := json.Unmarshal(raw, &envelope); err != nil {
			return nil, fmt.Errorf("invalid Rex %s: %w", key, err)
		}
		for field, expected := range scope {
			if value, ok := envelope[field]; ok && expected != "" {
				var id string
				if json.Unmarshal(value, &id) != nil || id != expected {
					return nil, fmt.Errorf("unexpected %s in Rex %s", field, key)
				}
			}
		}
		raw = envelope[key]
	}
	var result []T
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil, fmt.Errorf("missing Rex %s", key)
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, fmt.Errorf("invalid Rex %s: %w", key, err)
	}
	return result, nil
}

type entry struct {
	Blocks    []string `json:"block_ids"`
	ID, Label string
	Session   string `json:"session_id"`
	Window    string `json:"window_id"`
	Block     string `json:"block_id"`
}

// Older replies may omit a scoped ID or use id instead of the typed field.
// Any two supplied identities must agree.
func identity(value, fallback string) (string, bool) {
	id := cmp.Or(value, fallback)
	return id, validID(id) && (fallback == "" || id == fallback)
}

func (client *CLIClient) list(kind, session, window string) ([]entry, error) {
	if session != "" && !validID(session) || window != "" && !validID(window) {
		return nil, fmt.Errorf("invalid Rex list scope")
	}
	args := []string{kind, "ls", "--json"}
	if session != "" {
		args = append(args, "-s", session)
	} else if kind != "session" {
		args = append(args, "-A")
	}
	if window != "" {
		args = append(args, "-w", window)
	}
	raw, err := client.run("", args...)
	if err != nil {
		return nil, err
	}
	entries, err := rows[entry](raw, kind+"s", map[string]string{"session_id": session, "window_id": window})
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(entries))
	for i := range entries {
		item := &entries[i]
		typed := item.Session
		switch kind {
		case "block":
			typed = item.Block
		case "window":
			typed = item.Window
		}
		id, ok := identity(typed, item.ID)
		if !ok || seen[id] {
			return nil, fmt.Errorf("invalid or duplicate Rex %s ID", kind)
		}
		item.ID, seen[id] = id, true
	}
	return entries, nil
}

func (client *CLIClient) ListSessions() ([]Session, error) {
	entries, err := client.list("session", "", "")
	if err != nil {
		return nil, err
	}
	sessions := make([]Session, 0, len(entries))
	for _, item := range entries {
		sessions = append(sessions, Session{ID: item.ID, Label: item.Label})
	}
	return sessions, nil
}

func (client *CLIClient) CreateSession(label, cwd string) (Session, error) {
	if err := validateLaunch(label, cwd, nil, nil); err != nil {
		return Session{}, err
	}
	raw, err := client.run("", "session", "new", "--cwd", cwd, label)
	if err != nil {
		return Session{}, err
	}
	id := strings.TrimSpace(string(raw))
	switch {
	case strings.HasPrefix(id, "\""):
		if err := json.Unmarshal(raw, &id); err != nil {
			return Session{}, fmt.Errorf("invalid Rex session result: %w", err)
		}
	case strings.HasPrefix(id, "{"):
		var created entry
		if err := json.Unmarshal(raw, &created); err != nil {
			return Session{}, fmt.Errorf("invalid Rex session result: %w", err)
		}
		var ok bool
		if id, ok = identity(created.Session, created.ID); !ok {
			return Session{}, fmt.Errorf("unexpected Rex session identity")
		}
	}
	if !validID(id) || strings.HasPrefix(id, "[") || id == "null" {
		return Session{}, fmt.Errorf("invalid Rex session ID")
	}
	return Session{ID: id, Label: label}, nil
}

func (client *CLIClient) ListWindows(session string) ([]Window, error) {
	entries, err := client.list("window", session, "")
	if err != nil {
		return nil, err
	}
	windows := make([]Window, 0, len(entries))
	for _, item := range entries {
		sid, ok := identity(item.Session, session)
		if !ok {
			return nil, fmt.Errorf("unexpected Rex window identity")
		}
		windows = append(windows, Window{ID: item.ID, Label: item.Label, SessionID: sid})
	}
	return windows, nil
}

func (client *CLIClient) ListBlocks(session, window string) ([]Block, error) {
	entries, err := client.list("block", session, window)
	if err != nil {
		return nil, err
	}
	blocks := make([]Block, 0, len(entries))
	for _, item := range entries {
		sid, sessionOK := identity(item.Session, session)
		wid, windowOK := identity(item.Window, window)
		if !sessionOK || !windowOK {
			return nil, fmt.Errorf("unexpected Rex block identity")
		}
		blocks = append(blocks, Block{ID: item.ID, WindowID: wid, SessionID: sid, Label: item.Label, ProgramStatus: StatusUnknown})
	}
	return blocks, nil
}

func (client *CLIClient) InspectBlock(id string) (Block, error) {
	if !validID(id) {
		return Block{}, fmt.Errorf("explicit block required")
	}
	raw, err := client.run("", "block", "inspect", "-s", id, id, "--json")
	if err != nil {
		return Block{}, err
	}
	var info struct {
		Session string `json:"session_id"`
		Window  string `json:"window_id"`
		Block   entry
	}
	if err := json.Unmarshal(raw, &info); err != nil {
		return Block{}, err
	}
	bid, blockOK := identity(info.Block.Block, info.Block.ID)
	sid, sessionOK := identity(info.Session, info.Block.Session)
	wid, windowOK := identity(info.Block.Window, info.Window)
	if !blockOK || bid != id || !sessionOK || !windowOK {
		return Block{}, fmt.Errorf("unexpected block identity")
	}
	return Block{ID: bid, SessionID: sid, WindowID: wid, Label: info.Block.Label, ProgramStatus: StatusUnknown}, nil
}

// GetBlock also fetches the live program state. A missing or ambiguous record
// is deliberately unknown and must never authorize terminal input.
func (client *CLIClient) GetBlock(id string) (Block, error) {
	block, err := client.InspectBlock(id)
	if err != nil {
		return Block{}, err
	}
	block = client.WithStatus(block)
	if err := client.context().Err(); err != nil {
		return Block{}, err
	}
	return block, nil
}

func (client *CLIClient) WithStatus(block Block) Block {
	block.ProgramStatus, block.StatusTime = StatusUnknown, time.Time{}
	if !validID(block.ID) || !validID(block.SessionID) {
		return block
	}
	raw, err := client.run("", "block", "call", "-s", block.SessionID, "-b", block.ID, "program_status")
	if err == nil {
		block.ProgramStatus, block.StatusTime = statusRecord(raw, block)
	}
	return block
}

func readStatus(raw []byte) ProgramStatus {
	status, _ := statusRecord(raw, Block{})
	return status
}

func statusRecord(raw []byte, block Block) (ProgramStatus, time.Time) {
	type record struct {
		State, Status ProgramStatus
		Updated       time.Time `json:"updated_at"`
		SessionID     string    `json:"session_id"`
		BlockID       string    `json:"block_id"`
	}
	records, err := rows[record](raw, "records", map[string]string{"session_id": block.SessionID, "block_id": block.ID})
	if err != nil || len(records) != 1 {
		return StatusUnknown, time.Time{}
	}
	r := records[0]
	if block.ID != "" && r.BlockID != "" && block.ID != r.BlockID ||
		block.SessionID != "" && r.SessionID != "" && block.SessionID != r.SessionID {
		return StatusUnknown, time.Time{}
	}
	if r.State == "" {
		r.State = r.Status
	} else if r.Status != "" && r.Status != r.State {
		return StatusUnknown, time.Time{}
	}
	switch r.State {
	case StatusIdle, StatusWorking, StatusBlocked, StatusDone:
		return r.State, r.Updated
	default:
		return StatusUnknown, time.Time{}
	}
}

func (client *CLIClient) BlockCwd(blockID string) (string, error) {
	if !validID(blockID) {
		return "", fmt.Errorf("explicit block required")
	}
	raw, err := client.run("", "block", "call", "-b", blockID, "process")
	if err != nil {
		return "", err
	}
	var info struct {
		Foreground struct {
			Cwd string `json:"cwd"`
		} `json:"foreground"`
		Child struct {
			Cwd string `json:"cwd"`
		} `json:"child"`
	}
	if err := json.Unmarshal(raw, &info); err != nil {
		return "", fmt.Errorf("invalid Rex process info: %w", err)
	}
	return cmp.Or(info.Foreground.Cwd, info.Child.Cwd), nil
}
