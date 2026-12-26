package session

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

var testUUIDRe = regexp.MustCompile(`[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`)

func TestPrepareAndUUID(t *testing.T) {
	sessionsDir := filepath.Join(t.TempDir(), "sessions")

	cid, ctok := Prepare("claude", sessionsDir, "win-1", "@architect")
	if !testUUIDRe.MatchString(cid) || len(cid) != 36 {
		t.Fatalf("expected RFC 4122 UUID for claude, got %q", cid)
	}
	if !strings.HasPrefix(ctok, "p_") {
		t.Fatalf("expected pane token prefix p_, got %q", ctok)
	}

	pid, ptok := Prepare("pi", sessionsDir, "win-1", "@coder")
	if !strings.HasPrefix(pid, sessionsDir) || !strings.HasSuffix(pid, ".jsonl") {
		t.Fatalf("expected pi session file under sessionsDir, got %q", pid)
	}
	if !strings.HasPrefix(ptok, "p_") {
		t.Fatalf("expected pane token prefix p_, got %q", ptok)
	}

	xid, xtok := Prepare("codex", sessionsDir, "win-1", "@reviewer")
	if xid != "" || !strings.HasPrefix(xtok, "p_") {
		t.Fatalf("expected empty pre-assigned id and token for codex, got id=%q tok=%q", xid, xtok)
	}
}

func TestDiscoverCodexViaSQLiteIndex(t *testing.T) {
	codexHome := t.TempDir()
	rolloutDir := t.TempDir()
	padding := strings.Repeat("x", 120*1024) // > 64KB default bufio.Scanner limit, fits in 256KB head read
	idA := "01a2a7a5-0000-77a3-8dc7-000000000001"
	idB := "01a2a7a5-0000-77a3-8dc7-000000000002"
	tokA := "p_aaaa11112222"
	tokB := "p_bbbb33334444"
	fileA := filepath.Join(rolloutDir, "rollout-"+idA+".jsonl")
	fileB := filepath.Join(rolloutDir, "rollout-"+idB+".jsonl")
	contentA := fmt.Sprintf("{\"type\":\"session_meta\",\"payload\":{\"id\":\"%s\",\"pad\":\"%s\"}}\n{\"type\":\"response_item\",\"payload\":{\"text\":\"%s\"}}\n", idA, padding, FormatMarker(tokA))
	contentB := fmt.Sprintf("{\"type\":\"session_meta\",\"payload\":{\"id\":\"%s\"}}\n{\"type\":\"response_item\",\"payload\":{\"text\":\"%s\"}}\n", idB, FormatMarker(tokB))
	if err := os.WriteFile(fileA, []byte(contentA), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileB, []byte(contentB), 0o644); err != nil {
		t.Fatal(err)
	}

	// Missing SQLite DB returns (false) immediately without filesystem scanning.
	if got, ok := Discover("codex", tokA, "/tmp/proj", time.Now().Add(-10*time.Second), nil, DiscoverOptions{CodexHome: codexHome}); ok || got != "" {
		t.Fatalf("expected no match when SQLite DB is missing, got (%q, %v)", got, ok)
	}

	// Mock SQLite query path disambiguating concurrent panes in the same cwd.
	mockOpts := DiscoverOptions{
		CodexHome: codexHome,
		CodexSQLiteQuery: func(_ string, workDirs []string, _ int64) ([]CodexThreadRow, error) {
			if len(workDirs) == 0 {
				return nil, fmt.Errorf("expected workDirs")
			}
			return []CodexThreadRow{
				{ID: idA, RolloutPath: fileA},
				{ID: idB, RolloutPath: fileB},
			}, nil
		},
	}
	started := time.Now().Add(-10 * time.Second)
	if got, ok := Discover("codex", tokA, "/tmp/proj", started, nil, mockOpts); !ok || got != idA {
		t.Fatalf("Discover(tokA) = (%q, %v), want (%q, true)", got, ok, idA)
	}
	if got, ok := Discover("codex", tokB, "/tmp/proj", started, nil, mockOpts); !ok || got != idB {
		t.Fatalf("Discover(tokB) = (%q, %v), want (%q, true)", got, ok, idB)
	}
	// Unknown token must NOT guess one of the other panes.
	if got, ok := Discover("codex", "p_cccc55556666", "/tmp/proj", started, nil, mockOpts); ok || got != "" {
		t.Fatalf("expected no match for unknown token, got (%q, %v)", got, ok)
	}
	// Excluded ID is skipped.
	if got, ok := Discover("codex", tokA, "/tmp/proj", started, map[string]bool{idA: true}, mockOpts); ok || got != "" {
		t.Fatalf("expected excluded ID to be skipped, got (%q, %v)", got, ok)
	}

	// Real sqlite3 index test when sqlite3 CLI is installed.
	if _, err := exec.LookPath("sqlite3"); err == nil {
		dbPath := filepath.Join(codexHome, "state_5.sqlite")
		createdAt := time.Now().Unix()
		sql := fmt.Sprintf(
			"CREATE TABLE threads (id TEXT PRIMARY KEY, rollout_path TEXT NOT NULL, created_at INTEGER NOT NULL, cwd TEXT NOT NULL); "+
				"INSERT INTO threads VALUES ('%s', '%s', %d, '/tmp/proj'); "+
				"INSERT INTO threads VALUES ('%s', '%s', %d, '/tmp/proj');",
			idA, fileA, createdAt,
			idB, fileB, createdAt,
		)
		if out, err := exec.Command("sqlite3", "-batch", "-init", os.DevNull, dbPath, sql).CombinedOutput(); err != nil {
			t.Fatalf("sqlite3 setup failed: %v %s", err, out)
		}
		realOpts := DiscoverOptions{CodexHome: codexHome}
		if got, ok := Discover("codex", tokB, "/tmp/proj", started, nil, realOpts); !ok || got != idB {
			t.Fatalf("Discover via real sqlite3 = (%q, %v), want (%q, true)", got, ok, idB)
		}
	}
}

func TestResolveForResumeClaudeAndPi(t *testing.T) {
	tmp := t.TempDir()
	claudeHome := filepath.Join(tmp, "claude")
	projDir := filepath.Join(claudeHome, "projects", "-tmp-proj")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	id := "11111111-2222-4333-8444-555555555555"
	opts := DiscoverOptions{ClaudeHome: claudeHome}

	// Missing transcript -> graceful fallback
	if got, ok, reason := ResolveForResume("claude", id, "", "", time.Time{}, nil, opts); ok || got != "" || reason == "" {
		t.Fatalf("expected fallback for missing claude transcript, got (%q, %v, %q)", got, ok, reason)
	}

	// Present non-empty transcript -> resumable
	if err := os.WriteFile(filepath.Join(projDir, id+".jsonl"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, ok, reason := ResolveForResume("claude", id, "", "", time.Time{}, nil, opts); !ok || got != id || reason != "" {
		t.Fatalf("expected resumable claude session, got (%q, %v, %q)", got, ok, reason)
	}

	// Pi session file check
	piFile := filepath.Join(tmp, "pi-session.jsonl")
	if got, ok, _ := ResolveForResume("pi", piFile, "", "", time.Time{}, nil, opts); ok || got != "" {
		t.Fatalf("expected fallback for missing pi file, got (%q, %v)", got, ok)
	}
	if err := os.WriteFile(piFile, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, ok, _ := ResolveForResume("pi", piFile, "", "", time.Time{}, nil, opts); !ok || got != piFile {
		t.Fatalf("expected resumable pi file, got (%q, %v)", got, ok)
	}
}

func TestDiscoverOpenCode(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UTC()
	payload := fmt.Sprintf(`[
		{"id":"ses_old","directory":%q,"time":{"created":%d}},
		{"id":"ses_other","directory":"/somewhere/else","time":{"created":%d}},
		{"id":"ses_match","directory":%q,"time":{"created":%d}}
	]`, dir, now.Add(-10*time.Minute).UnixMilli(), now.UnixMilli(), dir, now.UnixMilli())

	opts := DiscoverOptions{
		OpenCodeList: func() ([]byte, error) { return []byte(payload), nil },
	}
	id, ok := Discover("opencode", "p_1234", dir, now.Add(-30*time.Second), nil, opts)
	if !ok || id != "ses_match" {
		t.Fatalf("Discover(opencode) = (%q, %v), want (ses_match, true)", id, ok)
	}
}
