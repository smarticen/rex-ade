package rex

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// ProgramStatus mirrors Rex's OSC 7501 Program Status Protocol states.
type ProgramStatus string

const (
	StatusIdle    ProgramStatus = "idle"
	StatusWorking ProgramStatus = "working"
	StatusBlocked ProgramStatus = "blocked"
	StatusDone    ProgramStatus = "done"
	StatusUnknown ProgramStatus = "unknown"
)

// Session represents a Rex session.
type Session struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// Window represents a Rex tab inside a session.
type Window struct {
	ID        string `json:"id"`
	SessionID string `json:"session_id"`
	Label     string `json:"label"`
}

// Block represents a Rex pane inside a window.
type Block struct {
	StatusTime    time.Time
	ID            string        `json:"id"`
	WindowID      string        `json:"window_id"`
	SessionID     string        `json:"session_id"`
	Label         string        `json:"label"`
	ProgramStatus ProgramStatus `json:"program_status"`
}

// SplitRequest describes parameters for spawning a new pane/block in Rex.
type SplitRequest struct {
	SessionID   string
	WindowID    string
	AnchorBlock string // optional block ID passed via -b
	Direction   string // "left" | "right" | "up" | "above" | "down" | "below" | "floating"
	Ratio       int    // optional split percentage (1..99) passed via --ratio
	Label       string
	Cwd         string
	Command     []string
	Env         map[string]string
	Focus       bool
}

// Client abstracts all interactions with the Rex server so business logic is
// 100% unit-testable and easily adaptable across Rex API revisions.
type Client interface {
	ListSessions() ([]Session, error)
	CreateSession(label, cwd string) (Session, error)
	FocusSession(sessionID string) error

	ListWindows(sessionID string) ([]Window, error)
	CreateWindow(sessionID, label, cwd string, cmd []string, env map[string]string) (Window, Block, error)
	FocusWindow(sessionID, windowID string) error
	CloseWindow(windowID string) error

	ListBlocks(sessionID, windowID string) ([]Block, error)
	GetBlock(blockID string) (Block, error)
	SplitBlock(req SplitRequest) (Block, error)
	ResizePane(sessionID, direction, beforeBlockID, afterBlockID string, ratio float64) error
	CloseBlock(blockID string) error
	SetBlockLabel(blockID, label string) error

	SendText(blockID, text string, pressEnter bool) error
	CaptureBlock(blockID string) (string, error)
}

// CLIClient invokes the local `rex` CLI (`rex run` / `rex api call block.event` / `rex send`).
type CLIClient struct {
	Bin string
}

var sendSubmitDelay = 350 * time.Millisecond

type blockPastePayload struct {
	Text string `json:"text"`
}

type blockPasteEvent struct {
	Type    string            `json:"type"`
	Payload blockPastePayload `json:"payload"`
}

type blockEventRequest struct {
	BlockID string          `json:"block_id"`
	Event   blockPasteEvent `json:"event"`
}

// NewCLIClient returns a CLIClient backed by the `rex` binary on PATH.
func NewCLIClient() *CLIClient {
	return &CLIClient{Bin: "rex"}
}

func (client *CLIClient) run(input string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, client.Bin, args...)
	cmd.Stdin = strings.NewReader(input)
	output, err := cmd.Output()
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			return nil, fmt.Errorf("rex %s: %w %s", args[0], err, exit.Stderr)
		}
		return nil, err
	}
	return output, nil
}
func (client *CLIClient) list(kind, session, window string) ([]entry, error) {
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
	var envelope map[string]json.RawMessage
	if json.Unmarshal(raw, &envelope) == nil {
		raw = envelope[kind+"s"]
	}
	var entries []entry
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, fmt.Errorf("invalid Rex %s list: %w", kind, err)
	}
	return entries, nil
}

type entry struct {
	Blocks    []string `json:"block_ids"`
	ID, Label string
	Session   string `json:"session_id"`
	Window    string `json:"window_id"`
	Block     string `json:"block_id"`
}

func first(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
func (client *CLIClient) ListSessions() ([]Session, error) {
	entries, err := client.list("session", "", "")
	var sessions []Session
	for _, item := range entries {
		sessions = append(sessions, Session{ID: first(item.ID, item.Session), Label: item.Label})
	}
	return sessions, err
}
func (client *CLIClient) CreateSession(label, cwd string) (Session, error) {
	raw, err := client.run("", "session", "new", "--cwd", cwd, label)
	return Session{ID: strings.TrimSpace(string(raw)), Label: label}, err
}
func (client *CLIClient) FocusSession(session string) error {
	_, err := client.run("", "api", "call", "client.session.select", encodeSession(session))
	return err
}
func encodeSession(session string) string {
	data, _ := json.Marshal(map[string]string{"session_id": session})
	return string(data)
}
func (client *CLIClient) ListWindows(session string) ([]Window, error) {
	entries, err := client.list("window", session, "")
	var windows []Window
	for _, item := range entries {
		windows = append(windows, Window{ID: first(item.ID, item.Window), Label: item.Label, SessionID: first(item.Session, session)})
	}
	return windows, err
}
func (client *CLIClient) ListBlocks(session, window string) ([]Block, error) {
	entries, err := client.list("block", session, window)
	var blocks []Block
	for _, item := range entries {
		block := Block{ID: first(item.ID, item.Block), WindowID: first(item.Window, window), SessionID: first(item.Session, session), Label: item.Label, ProgramStatus: StatusUnknown}
		if block.ID == "" {
			return nil, fmt.Errorf("missing Rex block ID")
		}
		blocks = append(blocks, block)
	}
	return blocks, err
}
func (client *CLIClient) GetBlock(id string) (Block, error) {
	if id == "" {
		return Block{}, fmt.Errorf("explicit block required")
	}
	raw, err := client.run("", "block", "inspect", "-s", id, id, "--json")
	if err != nil {
		return Block{}, err
	}
	var info struct {
		Session string `json:"session_id"`
		Block   entry
	}
	if err := json.Unmarshal(raw, &info); err != nil {
		return Block{}, err
	}
	block := Block{ID: first(info.Block.Block, info.Block.ID), SessionID: info.Session, WindowID: info.Block.Window, Label: info.Block.Label, ProgramStatus: StatusUnknown}
	if block.ID != id || block.SessionID == "" {
		return Block{}, fmt.Errorf("unexpected block identity")
	}
	raw, err = client.run("", "block", "call", "-s", block.SessionID, "-b", id, "program_status")
	if err == nil {
		block.ProgramStatus, block.StatusTime = statusRecord(raw)
	}
	return block, nil
}
func readStatus(raw []byte) ProgramStatus {
	status, _ := statusRecord(raw)
	return status
}
func statusRecord(raw []byte) (ProgramStatus, time.Time) {
	var records []struct {
		State, Status ProgramStatus
		Updated       time.Time `json:"updated_at"`
	}
	var envelope map[string]json.RawMessage
	if json.Unmarshal(raw, &envelope) == nil {
		raw = envelope["records"]
	}
	if json.Unmarshal(raw, &records) != nil || len(records) != 1 {
		return StatusUnknown, time.Time{}
	}
	if records[0].State != "" {
		return records[0].State, records[0].Updated
	}
	if records[0].Status != "" {
		return records[0].Status, records[0].Updated
	}
	return StatusUnknown, time.Time{}
}
func (client *CLIClient) launch(req SplitRequest) (Block, error) {
	args := []string{"run", "--json", "-s", req.SessionID, "--cwd", req.Cwd, "--shell=none"}
	ratioIdx := -1
	if req.WindowID != "" {
		direction := req.Direction
		switch direction {
		case "down":
			direction = "below"
		case "up":
			direction = "above"
		}
		args = append(args, "-w", req.WindowID)
		if req.AnchorBlock != "" {
			args = append(args, "-b", req.AnchorBlock)
		}
		args = append(args, "--split", direction)
		if req.Ratio > 0 && req.Ratio < 100 {
			ratioIdx = len(args)
			args = append(args, "--ratio", strconv.Itoa(req.Ratio))
		}
	}
	if req.Label != "" {
		args = append(args, "--label", req.Label)
	}
	if !req.Focus {
		args = append(args, "--focus=false")
	}
	for _, key := range []string{"REX_ADE_STATE_DIR", "REX_ADE_CONFIG_DIR", "PATH"} {
		if value := os.Getenv(key); value != "" {
			args = append(args, "--env", key+"="+value)
		}
	}
	for key, value := range req.Env {
		args = append(args, "--env", key+"="+value)
	}
	args = append(args, "--")
	args = append(args, req.Command...)
	raw, err := client.run("", args...)
	if err != nil && ratioIdx >= 0 && strings.Contains(err.Error(), "unknown flag: --ratio") {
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
	if len(created.Blocks) == 1 {
		created.Block = created.Blocks[0]
	}
	block := Block{SessionID: first(created.Session, req.SessionID), WindowID: first(created.Window, req.WindowID), ID: first(created.Block, created.ID), Label: req.Label}
	if block.ID == "" || block.WindowID == "" || block.SessionID != req.SessionID || (req.WindowID != "" && block.WindowID != req.WindowID) {
		return Block{}, fmt.Errorf("unexpected Rex creation result %s", raw)
	}
	return block, nil
}
func (client *CLIClient) CreateWindow(session, label, cwd string, command []string, env map[string]string) (Window, Block, error) {
	block, err := client.launch(SplitRequest{SessionID: session, Cwd: cwd, Command: command, Env: env, Focus: true})
	if err != nil {
		return Window{}, Block{}, err
	}
	window := Window{SessionID: session, ID: block.WindowID, Label: label}
	_, err = client.run("", "window", "rename", "-s", session, window.ID, label)
	return window, block, err
}
func (client *CLIClient) SplitBlock(req SplitRequest) (Block, error) { return client.launch(req) }
func (client *CLIClient) ResizePane(sessionID, direction, beforeBlockID, afterBlockID string, ratio float64) error {
	if sessionID == "" {
		return fmt.Errorf("explicit session required")
	}
	if beforeBlockID == "" || afterBlockID == "" {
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
func (client *CLIClient) FocusWindow(sessionID, windowID string) error {
	var sessionErr error
	if sessionID != "" {
		sessionErr = client.FocusSession(sessionID)
	}
	if windowID != "" {
		args := []string{"window", "select"}
		if sessionID != "" {
			args = append(args, "-s", sessionID)
		}
		args = append(args, windowID)
		if _, err := client.run("", args...); err != nil && sessionErr != nil {
			return sessionErr
		}
	}
	return sessionErr
}
func (client *CLIClient) CloseWindow(id string) error {
	_, err := client.run("", "window", "close", id)
	return err
}
func (client *CLIClient) CloseBlock(id string) error {
	_, err := client.run("", "block", "close", id)
	return err
}
func (client *CLIClient) SetBlockLabel(id, label string) error {
	_, err := client.run("", "block", "rename", id, label)
	return err
}
func (client *CLIClient) pasteText(id, body string) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(blockEventRequest{
		BlockID: id,
		Event: blockPasteEvent{
			Type:    "paste",
			Payload: blockPastePayload{Text: body},
		},
	}); err != nil {
		return err
	}
	_, err := client.run(strings.TrimSuffix(buf.String(), "\n"), "api", "call", "-s", id, "block.event", "-")
	return err
}

func (client *CLIClient) SendText(id, body string, submit bool) error {
	if id == "" {
		return fmt.Errorf("explicit block required")
	}
	if err := client.pasteText(id, body); err != nil {
		if _, fallbackErr := client.run(body, "send", "-b", id); fallbackErr != nil {
			return fallbackErr
		}
	}
	if submit {
		if sendSubmitDelay > 0 {
			time.Sleep(sendSubmitDelay)
		}
		_, err := client.run("", "send-key", "-b", id, "enter")
		return err
	}
	return nil
}
func (client *CLIClient) CaptureBlock(id string) (string, error) {
	raw, err := client.run("", "capture", "-b", id)
	return string(raw), err
}

// ResizeCall records a ResizePane invocation on MockClient.
type ResizeCall struct {
	SessionID     string
	Direction     string
	BeforeBlockID string
	AfterBlockID  string
	Ratio         float64
}

// MockClient is an in-memory Rex client for unit tests.
type MockClient struct {
	Sessions      map[string]Session
	Windows       map[string]Window
	Blocks        map[string]Block
	Sent          map[string][]string
	Resizes       []ResizeCall
	Focused       string
	FocusedWindow string
	nextID        int
}

func NewMockClient() *MockClient {
	return &MockClient{
		Sessions: map[string]Session{},
		Windows:  map[string]Window{},
		Blocks:   map[string]Block{},
		Sent:     map[string][]string{},
	}
}

func (m *MockClient) genID(prefix string) string {
	m.nextID++
	return fmt.Sprintf("%s-%04d", prefix, m.nextID)
}

func (m *MockClient) ListSessions() ([]Session, error) {
	out := make([]Session, 0, len(m.Sessions))
	for _, s := range m.Sessions {
		out = append(out, s)
	}
	return out, nil
}

func (m *MockClient) CreateSession(label, _ string) (Session, error) {
	s := Session{ID: m.genID("ses"), Label: label}
	m.Sessions[s.ID] = s
	return s, nil
}

func (m *MockClient) FocusSession(sessionID string) error {
	m.Focused = sessionID
	return nil
}

func (m *MockClient) ListWindows(sessionID string) ([]Window, error) {
	var out []Window
	for _, w := range m.Windows {
		if sessionID == "" || w.SessionID == sessionID {
			out = append(out, w)
		}
	}
	return out, nil
}

func (m *MockClient) CreateWindow(sessionID, label, _ string, _ []string, _ map[string]string) (Window, Block, error) {
	w := Window{ID: m.genID("win"), SessionID: sessionID, Label: label}
	b := Block{ID: m.genID("blk"), WindowID: w.ID, SessionID: sessionID, Label: "@lead", ProgramStatus: StatusIdle}
	m.Windows[w.ID] = w
	m.Blocks[b.ID] = b
	return w, b, nil
}

func (m *MockClient) FocusWindow(sessionID, windowID string) error {
	m.Focused = sessionID
	m.FocusedWindow = windowID
	return nil
}

func (m *MockClient) CloseWindow(windowID string) error {
	delete(m.Windows, windowID)
	for id, b := range m.Blocks {
		if b.WindowID == windowID {
			delete(m.Blocks, id)
		}
	}
	return nil
}

func (m *MockClient) ListBlocks(sessionID, windowID string) ([]Block, error) {
	var out []Block
	for _, b := range m.Blocks {
		if (sessionID == "" || b.SessionID == sessionID) && (windowID == "" || b.WindowID == windowID) {
			out = append(out, b)
		}
	}
	return out, nil
}

func (m *MockClient) GetBlock(blockID string) (Block, error) {
	b, ok := m.Blocks[blockID]
	if !ok {
		return Block{}, fmt.Errorf("block %q not found", blockID)
	}
	return b, nil
}

func (m *MockClient) SplitBlock(req SplitRequest) (Block, error) {
	b := Block{
		ID:            m.genID("blk"),
		WindowID:      req.WindowID,
		SessionID:     req.SessionID,
		Label:         req.Label,
		ProgramStatus: StatusWorking,
	}
	m.Blocks[b.ID] = b
	return b, nil
}

func (m *MockClient) ResizePane(sessionID, direction, beforeBlockID, afterBlockID string, ratio float64) error {
	if sessionID == "" || beforeBlockID == "" || afterBlockID == "" || beforeBlockID == afterBlockID {
		return fmt.Errorf("invalid resize target")
	}
	if direction != "horizontal" && direction != "vertical" {
		return fmt.Errorf("invalid resize direction %q", direction)
	}
	if ratio <= 0 || ratio >= 1 {
		return fmt.Errorf("resize ratio must be between 0 and 1, got %v", ratio)
	}
	if _, ok := m.Blocks[beforeBlockID]; !ok {
		return fmt.Errorf("block %q not found", beforeBlockID)
	}
	if _, ok := m.Blocks[afterBlockID]; !ok {
		return fmt.Errorf("block %q not found", afterBlockID)
	}
	m.Resizes = append(m.Resizes, ResizeCall{
		SessionID:     sessionID,
		Direction:     direction,
		BeforeBlockID: beforeBlockID,
		AfterBlockID:  afterBlockID,
		Ratio:         ratio,
	})
	return nil
}

func (m *MockClient) CloseBlock(blockID string) error {
	delete(m.Blocks, blockID)
	return nil
}

func (m *MockClient) SetBlockLabel(blockID, label string) error {
	b, ok := m.Blocks[blockID]
	if !ok {
		return fmt.Errorf("block %q not found", blockID)
	}
	b.Label = label
	m.Blocks[blockID] = b
	return nil
}

func (m *MockClient) SendText(blockID, text string, _ bool) error {
	if _, ok := m.Blocks[blockID]; !ok {
		return fmt.Errorf("block %q not found", blockID)
	}
	m.Sent[blockID] = append(m.Sent[blockID], text)
	return nil
}

func (m *MockClient) CaptureBlock(blockID string) (string, error) {
	return strings.Join(m.Sent[blockID], "\n"), nil
}
