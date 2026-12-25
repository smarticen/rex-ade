package session

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const codexHeadReadBytes = 256 * 1024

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
			_ = os.MkdirAll(sessionsDir, 0o700)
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
}

// DiscoverOptions overrides local CLI storage locations and commands (primarily for testing).
type DiscoverOptions struct {
	CodexHome        string
	ClaudeHome       string
	CodexSQLiteQuery func(dbPath string, workDirs []string, minCreatedUnix int64) ([]CodexThreadRow, error)
	OpenCodeList     func() ([]byte, error)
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
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".claude")
}

// Discover attempts to locate the persisted native session ID for an agent pane launched with paneToken.
func Discover(harness, paneToken, workDir string, startedAt time.Time, excludeIDs map[string]bool, opts DiscoverOptions) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(harness)) {
	case "codex":
		return discoverCodex(paneToken, workDir, startedAt, excludeIDs, opts)
	case "opencode":
		return discoverOpenCode(workDir, startedAt, excludeIDs, opts.OpenCodeList)
	default:
		return "", false
	}
}

// ResolveForResume determines whether a pane can resume its native conversation and returns the session ID.
// If no persisted conversation exists on disk (e.g., pane closed before first user turn), resumable is false
// and reason describes why so the caller can fall back cleanly to a fresh launch.
func ResolveForResume(harness, existingID, paneToken, workDir string, startedAt time.Time, excludeIDs map[string]bool, opts DiscoverOptions) (sessionID string, resumable bool, reason string) {
	switch strings.ToLower(strings.TrimSpace(harness)) {
	case "claude", "claude-code", "claude_code":
		if existingID == "" {
			return "", false, "no session id recorded"
		}
		if !opts.SkipVerify && !claudeSessionExists(opts.claudeHome(), existingID) {
			return "", false, "no persisted claude conversation yet"
		}
		return existingID, true, ""
	case "pi":
		if existingID == "" {
			return "", false, "no session file recorded"
		}
		if !opts.SkipVerify {
			info, err := os.Stat(existingID)
			if err != nil || info.Size() == 0 {
				return "", false, "no persisted pi session yet"
			}
		}
		return existingID, true, ""
	case "codex":
		if existingID != "" {
			return existingID, true, ""
		}
		if id, ok := Discover("codex", paneToken, workDir, startedAt, excludeIDs, opts); ok {
			return id, true, ""
		}
		return "", false, "no persisted codex rollout found"
	case "opencode":
		if existingID != "" {
			return existingID, true, ""
		}
		if id, ok := Discover("opencode", paneToken, workDir, startedAt, excludeIDs, opts); ok {
			return id, true, ""
		}
		return "", false, "no opencode session found"
	default:
		if existingID != "" {
			return existingID, true, ""
		}
		return "", false, "no session id recorded"
	}
}

func claudeSessionExists(claudeHome, sessionID string) bool {
	if claudeHome == "" || sessionID == "" {
		return false
	}
	projectsDir := filepath.Join(claudeHome, "projects")
	target := sessionID + ".jsonl"
	entries, err := os.ReadDir(projectsDir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() {
			if e.Name() == target {
				if info, err := e.Info(); err == nil && info.Size() > 0 {
					return true
				}
			}
			continue
		}
		candidate := filepath.Join(projectsDir, e.Name(), target)
		if info, err := os.Stat(candidate); err == nil && info.Size() > 0 {
			return true
		}
	}
	return false
}

func discoverCodex(paneToken, workDir string, startedAt time.Time, excludeIDs map[string]bool, opts DiscoverOptions) (string, bool) {
	codexHome := opts.codexHome()
	if codexHome == "" || paneToken == "" {
		return "", false
	}
	dbPath := findLatestCodexStateDB(codexHome)
	if dbPath == "" && opts.CodexSQLiteQuery == nil {
		return "", false
	}
	queryFn := opts.CodexSQLiteQuery
	if queryFn == nil {
		queryFn = queryCodexSQLite
	}
	var workDirs []string
	if workDir != "" {
		workDirs = append(workDirs, workDir)
		if norm := cleanAbs(workDir); norm != "" && norm != workDir {
			workDirs = append(workDirs, norm)
		}
	}
	var minCreated int64
	if !startedAt.IsZero() {
		minCreated = startedAt.Add(-5 * time.Second).Unix()
	}
	rows, err := queryFn(dbPath, workDirs, minCreated)
	if err != nil {
		return "", false
	}
	markerBytes := []byte(FormatMarker(paneToken))
	for _, row := range rows {
		if row.ID == "" || excludeIDs[row.ID] || row.RolloutPath == "" {
			continue
		}
		if rolloutHeadHasMarker(row.RolloutPath, markerBytes) {
			return row.ID, true
		}
	}
	return "", false
}

func findLatestCodexStateDB(codexHome string) string {
	entries, err := os.ReadDir(codexHome)
	if err != nil {
		return ""
	}
	bestNum := -1
	bestPath := ""
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasPrefix(name, "state_") || !strings.HasSuffix(name, ".sqlite") {
			continue
		}
		numStr := strings.TrimSuffix(strings.TrimPrefix(name, "state_"), ".sqlite")
		n, err := strconv.Atoi(numStr)
		if err != nil || n < bestNum {
			continue
		}
		bestNum = n
		bestPath = filepath.Join(codexHome, name)
	}
	return bestPath
}

func queryCodexSQLite(dbPath string, workDirs []string, minCreatedUnix int64) ([]CodexThreadRow, error) {
	if dbPath == "" {
		return nil, fmt.Errorf("missing db path")
	}
	var conds []string
	if minCreatedUnix > 0 {
		conds = append(conds, fmt.Sprintf("created_at >= %d", minCreatedUnix))
	}
	if len(workDirs) > 0 {
		quoted := make([]string, 0, len(workDirs))
		for _, d := range workDirs {
			quoted = append(quoted, "'"+strings.ReplaceAll(d, "'", "''")+"'")
		}
		conds = append(conds, fmt.Sprintf("cwd IN (%s)", strings.Join(quoted, ",")))
	}
	query := "SELECT id, rollout_path FROM threads"
	if len(conds) > 0 {
		query += " WHERE " + strings.Join(conds, " AND ")
	}
	query += " ORDER BY created_at DESC LIMIT 24;"

	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sqlite3", "-readonly", "-separator", "\t", dbPath, query)
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var rows []CodexThreadRow
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		id, rolloutPath, ok := strings.Cut(line, "\t")
		if !ok || id == "" || rolloutPath == "" {
			continue
		}
		rows = append(rows, CodexThreadRow{ID: id, RolloutPath: rolloutPath})
	}
	return rows, nil
}

func rolloutHeadHasMarker(path string, markerBytes []byte) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	head, err := io.ReadAll(io.LimitReader(f, codexHeadReadBytes))
	if err != nil || len(head) == 0 {
		return false
	}
	return bytes.Contains(head, markerBytes)
}

func discoverOpenCode(workDir string, startedAt time.Time, excludeIDs map[string]bool, listFn func() ([]byte, error)) (string, bool) {
	if listFn == nil {
		listFn = func() ([]byte, error) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			return exec.CommandContext(ctx, "opencode", "session", "list", "--format", "json").Output()
		}
	}
	raw, err := listFn()
	if err != nil || len(raw) == 0 {
		return "", false
	}

	type ocEntry struct {
		ID        string `json:"id"`
		Directory string `json:"directory"`
		Cwd       string `json:"cwd"`
		Path      string `json:"path"`
		Time      struct {
			Created int64 `json:"created"`
			Updated int64 `json:"updated"`
		} `json:"time"`
		CreatedAt string `json:"created_at"`
		UpdatedAt string `json:"updated_at"`
	}

	var entries []ocEntry
	if err := json.Unmarshal(raw, &entries); err != nil {
		var envelope struct {
			Sessions []ocEntry `json:"sessions"`
		}
		if err2 := json.Unmarshal(raw, &envelope); err2 != nil {
			return "", false
		}
		entries = envelope.Sessions
	}

	normDir := cleanAbs(workDir)
	var cutoff time.Time
	if !startedAt.IsZero() {
		cutoff = startedAt.Add(-5 * time.Second)
	}

	type candidate struct {
		id string
		ts time.Time
	}
	var matches []candidate
	for _, e := range entries {
		if e.ID == "" || excludeIDs[e.ID] {
			continue
		}
		dir := e.Directory
		if dir == "" {
			dir = e.Cwd
		}
		if dir == "" {
			dir = e.Path
		}
		if normDir != "" && dir != "" && cleanAbs(dir) != normDir {
			continue
		}
		ts := parseOpenCodeTime(e.Time.Created, e.Time.Updated, e.CreatedAt, e.UpdatedAt)
		if !cutoff.IsZero() && !ts.IsZero() && ts.Before(cutoff) {
			continue
		}
		matches = append(matches, candidate{id: e.ID, ts: ts})
	}
	if len(matches) == 0 {
		return "", false
	}
	sort.Slice(matches, func(i, j int) bool {
		return matches[i].ts.After(matches[j].ts)
	})
	return matches[0].id, true
}

func parseOpenCodeTime(createdMs, updatedMs int64, createdStr, updatedStr string) time.Time {
	if createdMs > 0 {
		if createdMs > 1e12 {
			return time.UnixMilli(createdMs)
		}
		return time.Unix(createdMs, 0)
	}
	if updatedMs > 0 {
		if updatedMs > 1e12 {
			return time.UnixMilli(updatedMs)
		}
		return time.Unix(updatedMs, 0)
	}
	for _, s := range []string{createdStr, updatedStr} {
		if s == "" {
			continue
		}
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return t
		}
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

func cleanAbs(p string) string {
	if p == "" {
		return ""
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved
	}
	return abs
}
