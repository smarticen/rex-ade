package rex

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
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

// LayerRequest describes a floating layer to create via session.new_layer.
type LayerRequest struct {
	SessionID string
	WindowID  string
	Bounds    [4]float64
	Label     string
	Cwd       string
	Command   []string
	Env       map[string]string
	Focus     bool
}

// Layer is the result of creating a floating layer.
type Layer struct {
	ID       string   `json:"layer_id"`
	BlockIDs []string `json:"block_ids"`
}

// FloatingLayer is a floating layer observed in session.view.
type FloatingLayer struct {
	InactiveWindow bool
	LayerID        string
	Blocks         []Block
	Minimized      bool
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

	CreateLayer(req LayerRequest) (Layer, error)
	ListFloatingLayers(sessionID, windowID string) ([]FloatingLayer, error)
	FocusBlock(sessionID, blockID string) error
	RaiseLayer(sessionID, layerID string) error
	SetLayerState(sessionID, layerID, state string, focus bool) error
	BlockCwd(blockID string) (string, error)

	SendText(blockID, text string, pressEnter bool) error
	CaptureBlock(blockID string) (string, error)
}

// CLIClient invokes the local `rex` CLI (`rex run` / `rex api call block.event` / `rex send`).
type CLIClient struct {
	ctx context.Context
	Bin string
}

// NewCLIClient returns a CLIClient backed by the `rex` binary on PATH,
// falling back to well-known install locations when PATH is minimal (for
// example when spawned by the Rex server from a desktop launch).
func NewCLIClient() *CLIClient {
	return &CLIClient{Bin: resolveRexBin()}
}

func resolveRexBin() string {
	if bin := strings.TrimSpace(os.Getenv("REX_BIN")); bin != "" {
		return bin
	}
	if path, err := exec.LookPath("rex"); err == nil {
		return path
	}
	for _, candidate := range rexBinCandidates() {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	return "rex"
}

func rexBinCandidates() []string {
	var candidates []string
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidates = append(candidates,
			filepath.Join(home, ".local", "bin", "rex"),
			filepath.Join(home, "Library", "Application Support", "com.superlogical.rex", "RexServer", "Versions", "Current", "Rex Server.app", "Contents", "MacOS", "rex"),
			filepath.Join(home, "Library", "Application Support", "com.superlogical.rex", "RexServer", "Rex Server.app", "Contents", "MacOS", "rex"),
		)
	}
	return append(candidates,
		"/Applications/Rex.app/Contents/MacOS/rex",
		"/opt/homebrew/bin/rex",
		"/usr/local/bin/rex",
	)
}

// WithContext returns a copy so concurrent consumers can cancel their own probes.
func (client *CLIClient) WithContext(ctx context.Context) *CLIClient {
	c := *client
	c.ctx = ctx
	return &c
}

// Rex IDs are opaque. Keep positional arguments from becoming options or
// accidentally selecting a default target, without imposing a UUID format.
func validID(id string) bool {
	return id != "" && id[0] != '-' && utf8.ValidString(id) && strings.IndexFunc(id, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) < 0
}

func validLabel(label string) bool {
	return !strings.HasPrefix(label, "-") && utf8.ValidString(label) && strings.IndexFunc(label, unicode.IsControl) < 0
}

func validText(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}

// Keep CLI and JSON launches equivalent. The latter would otherwise silently
// replace invalid UTF-8 or pass a NUL byte through to a server-side exec.
func validateLaunch(label, cwd string, command []string, env map[string]string) error {
	if !validLabel(label) || !validText(cwd) {
		return fmt.Errorf("invalid Rex label or working directory")
	}
	if len(command) > 0 && strings.TrimSpace(command[0]) == "" {
		return fmt.Errorf("empty launch executable")
	}
	for _, arg := range command {
		if !validText(arg) {
			return fmt.Errorf("invalid launch argument")
		}
	}
	for key, value := range env {
		if key == "" || !validLabel(key) || strings.ContainsRune(key, '=') || !validText(value) {
			return fmt.Errorf("invalid launch environment")
		}
	}
	return nil
}

func (client *CLIClient) context() context.Context {
	if client.ctx != nil {
		return client.ctx
	}
	return context.Background()
}

func (client *CLIClient) run(input string, args ...string) ([]byte, error) {
	if len(args) == 0 {
		return nil, fmt.Errorf("missing Rex command")
	}
	ctx, cancel := context.WithTimeout(client.context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, client.Bin, args...)
	cmd.Stdin = strings.NewReader(input)
	output, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if exit, ok := err.(*exec.ExitError); ok {
			return nil, fmt.Errorf("rex %s: %w %s", args[0], err, exit.Stderr)
		}
		return nil, err
	}
	return output, nil
}

// Only the CLI's explicit diagnostic can authorize retrying a mutating call.
// Avoid matching incidental text in a wrapped transport error or usage footer.
func rejection(err error) string {
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return ""
	}
	line, _, _ := strings.Cut(strings.TrimSpace(string(exit.Stderr)), "\n")
	line = strings.TrimPrefix(strings.ToLower(line), "rex: ")
	line = strings.TrimPrefix(line, "error: ")
	line = strings.TrimPrefix(line, "rpc error: code = unimplemented desc = ")
	line = strings.NewReplacer("\"", "", "'", "", ":", " ").Replace(line)
	return strings.Join(strings.Fields(line), " ")
}

func (client *CLIClient) ReloadConfig() error {
	_, err := client.run("", "config", "reload")
	return err
}

func (client *CLIClient) WaitBlock(id string) error {
	if !validID(id) {
		return fmt.Errorf("explicit block required")
	}
	// A delegated worker may legitimately run longer than the RPC timeout.
	ctx := client.context()
	err := exec.CommandContext(ctx, client.Bin, "wait", id).Run()
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}
