package session

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var nonSlugRe = regexp.MustCompile(`[^a-z0-9-]+`)

// NewUUID generates an RFC 4122 v4 UUID string.
func NewUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// NewPaneToken generates a short random correlation token embedded in startup instructions
// so rollout-based CLIs (such as Codex) can be matched deterministically across concurrent panes.
func NewPaneToken() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "p_" + hex.EncodeToString(b[:])
}

// FormatMarker formats the correlation marker embedded into an agent's startup context.
func FormatMarker(token string) string {
	if token == "" {
		return ""
	}
	return fmt.Sprintf("[rex-ade-pane:%s]", token)
}

func sanitize(s string) string {
	s = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(s, "@")))
	s = nonSlugRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if s == "" {
		return "pane"
	}
	return s
}

// Prepare generates correlation metadata before launching a new agent pane.
// For harnesses that support pre-assigned session IDs or files (claude, pi), it also returns sessionID.
func Prepare(harness, sessionsDir, taskID, alias string) (sessionID, paneToken string) {
	paneToken = NewPaneToken()
	switch strings.ToLower(strings.TrimSpace(harness)) {
	case "claude", "claude-code", "claude_code":
		return NewUUID(), paneToken
	case "pi":
		if sessionsDir != "" {
			if err := os.MkdirAll(sessionsDir, 0o700); err != nil {
				return "", paneToken
			}
			filename := fmt.Sprintf("%s-%s-%s.jsonl", sanitize(taskID), sanitize(alias), paneToken)
			return filepath.Join(sessionsDir, filename), paneToken
		}
		return "", paneToken
	default:
		return "", paneToken
	}
}

// CodexThreadRow represents one indexed row from Codex's state_*.sqlite threads table.
type CodexThreadRow struct {
	ID          string
	RolloutPath string
	CreatedUnix int64 // Optional for injected indexes. Zero means unavailable.
}

// DiscoverOptions overrides local CLI storage locations and commands (primarily for testing).
type DiscoverOptions struct {
	CodexHome        string
	ClaudeHome       string
	CodexSQLiteQuery func(dbPath string, workDirs []string, minCreatedUnix int64) ([]CodexThreadRow, error)
	OpenCodeList     func() ([]byte, error)
	OpenCodeBin      string
	OpenCodePanes    []PaneLifetime
	SkipVerify       bool
}

func (o DiscoverOptions) codexHome() string {
	if o.CodexHome != "" {
		return o.CodexHome
	}
	if env := os.Getenv("CODEX_HOME"); env != "" {
		return env
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".codex")
}

func (o DiscoverOptions) claudeHome() string {
	if o.ClaudeHome != "" {
		return o.ClaudeHome
	}
	if env := os.Getenv("CLAUDE_CONFIG_DIR"); env != "" {
		return env
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".claude")
}
