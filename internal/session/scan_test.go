package session

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func fixture(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestOpenCodeRequiresUniqueCreationEvidence(t *testing.T) {
	dir := t.TempDir()
	start := time.Unix(1_800_000_000, 0).UTC()
	raw := fmt.Sprintf(`{"sessions":[
		{"id":"old","directory":%q,"created_at":%q,"updated_at":%q},
		{"id":"first","cwd":%q,"time":{"created":%d}},
		{"id":"second","path":%q,"created":%d},
		{"id":"second","path":%q,"created_at":%q},
		{"id":"unrelated","time":{"created":%d}},
		{"id":"missing-creation","directory":%q,"time":{"updated":%d}}
	]}`, dir, start.Add(-time.Hour).Format(time.RFC3339), start.Format(time.RFC3339),
		dir, start.Add(-5*time.Second).UnixMilli(), dir, start.Unix(), dir, start.Format(time.RFC3339), start.UnixMilli(), dir, start.UnixMilli())
	calls := 0
	s := NewScan(DiscoverOptions{OpenCodeList: func() ([]byte, error) {
		calls++
		return []byte(raw), nil
	}})
	if _, ok := s.Discover("opencode", "", "", start, nil); ok {
		t.Fatal("accepted an unknown working directory")
	}
	if _, ok := s.Discover("opencode", "", dir, time.Time{}, nil); ok || calls != 0 {
		t.Fatal("probed without a launch time")
	}
	if id, ok, reason := s.ResolveForResume("opencode", "", "", dir, start, nil); ok || id != "" || reason == "" {
		t.Fatalf("guessed between sessions: %q, %v, %q", id, ok, reason)
	}
	if id, ok := s.Discover("opencode", "", dir, start, map[string]bool{"first": true}); !ok || id != "second" {
		t.Fatalf("unique unassigned session: %q, %v", id, ok)
	}
	if id, ok := s.Discover("opencode", "", dir, start.Add(6*time.Second), nil); ok || id != "" {
		t.Fatalf("stale row or timestamp substitution: %q, %v", id, ok)
	}
	if id, ok, _ := s.ResolveForResume("OpenCode", "explicit", "", dir, start, nil); !ok || id != "explicit" || calls != 1 {
		t.Fatalf("recorded session or cached list lost: %q, %v, %d calls", id, ok, calls)
	}
}

func TestScanConcurrentPerWorkspaceLookup(t *testing.T) {
	home, work := t.TempDir(), t.TempDir()
	for _, name := range []string{"state_9.sqlite", "state_10.sqlite", "state_8.sqlite", "state_+999.sqlite", "state_11.sqlite-wal", "state_old.sqlite", "state_.sqlite"} {
		fixture(t, home, name, "synthetic")
	}
	if err := os.Mkdir(filepath.Join(home, "state_99.sqlite"), 0700); err != nil {
		t.Fatal(err)
	}
	var rows []CodexThreadRow
	start := time.Unix(1_800_000_000, 0)
	for i := range 12 {
		token := fmt.Sprintf("p_%d", i)
		path := fixture(t, home, token+".jsonl", FormatMarker(token))
		rows = append(rows, CodexThreadRow{ID: fmt.Sprintf("role-%d", i), RolloutPath: path, CreatedUnix: start.Unix() + int64(i)})
	}
	var queries, lists atomic.Int32
	opts := DiscoverOptions{
		CodexHome: home,
		CodexSQLiteQuery: func(db string, dirs []string, min int64) ([]CodexThreadRow, error) {
			queries.Add(1)
			if db != filepath.Join(home, "state_10.sqlite") || len(dirs) == 0 || dirs[0] != work || min != 0 {
				t.Errorf("bad shared query %q, %v, %d", db, dirs, min)
			}
			return rows, nil
		},
		OpenCodeList: func() ([]byte, error) {
			lists.Add(1)
			return []byte(fmt.Sprintf(`[{"id":"oc","directory":%q,"created":%d}]`, work, start.UnixMilli())), nil
		},
	}
	scan := NewScan(opts)
	var wg sync.WaitGroup
	for i := range rows {
		wg.Go(func() {
			token := fmt.Sprintf("p_%d", i)
			id, ok := scan.Discover("codex", token, work, start.Add(time.Duration(i)*time.Second), nil)
			if !ok || id != rows[i].ID {
				t.Errorf("role %d attached to %q", i, id)
			}
			if id, ok := scan.Discover("opencode", "", work, start, nil); !ok || id != "oc" {
				t.Errorf("opencode %q, %v", id, ok)
			}
		})
	}
	wg.Wait()
	if queries.Load() != 1 || lists.Load() != 1 {
		t.Fatalf("made %d queries and %d listings", queries.Load(), lists.Load())
	}
	// The marker cache is local to one scan. It must not cache a result
	// across changing exclusion sets or ignore individual launch times.
	if err := os.Remove(rows[0].RolloutPath); err != nil {
		t.Fatal(err)
	}
	if id, ok, _ := scan.ResolveForResume("codex", "", "p_0", work, start, nil); !ok || id != "role-0" {
		t.Fatal("reread a cached rollout")
	}
	if _, ok := scan.Discover("codex", "p_0", work, start, map[string]bool{"role-0": true}); ok {
		t.Fatal("ignored new exclusions")
	}
	if _, ok := scan.Discover("codex", "p_0", work, start.Add(6*time.Second), nil); ok {
		t.Fatal("ignored pane cutoff")
	}
	if _, ok := NewScan(opts).Discover("codex", "p_0", work, start, nil); ok || queries.Load() != 2 {
		t.Fatal("reused a stale scan")
	}
}

func TestAmbiguousCodexMarkersAndFailureRecovery(t *testing.T) {
	dir := t.TempDir()
	token := "p_target"
	one := fixture(t, dir, "one.jsonl", FormatMarker(token))
	two := fixture(t, dir, "two.jsonl", FormatMarker(token))
	late := fixture(t, dir, "late.jsonl", strings.Repeat("x", codexHeadReadBytes)+FormatMarker(token))
	mixed := fixture(t, dir, "mixed.jsonl", FormatMarker("p_another")+FormatMarker(token))
	queries := 0
	opts := DiscoverOptions{CodexHome: dir, CodexSQLiteQuery: func(string, []string, int64) ([]CodexThreadRow, error) {
		queries++
		if queries == 1 {
			return nil, errors.New("busy")
		}
		return []CodexThreadRow{
			{ID: "one", RolloutPath: one}, {ID: "two", RolloutPath: two},
			{ID: "late", RolloutPath: late}, {ID: "dir", RolloutPath: dir},
			{ID: "copied-prompt", RolloutPath: mixed},
		}, nil
	}}
	scan := NewScan(opts)
	for range 2 {
		if _, ok := scan.Discover("codex", token, dir, time.Time{}, nil); ok || queries != 1 {
			t.Fatal("failed query repeatedly retried during a scan")
		}
	}
	scan = NewScan(opts)
	if id, ok := scan.Discover("codex", token, dir, time.Time{}, nil); ok || id != "" || queries != 2 {
		t.Fatalf("accepted two candidates: %q, %v, queries %d", id, ok, queries)
	}
	if id, ok := scan.Discover("codex", token, dir, time.Time{}, map[string]bool{"two": true}); !ok || id != "one" {
		t.Fatalf("bounded scan or exclusions failed: %q, %v", id, ok)
	}
}

func TestSQLiteProbeReadOnly(t *testing.T) {
	args := codexSQLiteArgs("fake.sqlite", []string{"work's area", "second"}, 456)
	want := []string{"-batch", "-readonly", "-init", os.DevNull, "-noheader", "-separator", "\t", "fake.sqlite",
		"SELECT hex(id),hex(rollout_path),created_at FROM threads WHERE created_at >= 456 AND cwd IN ('work''s area','second') ORDER BY created_at DESC LIMIT 24;"}
	if !slices.Equal(args, want) {
		t.Fatalf("sqlite3 arguments: %q", args)
	}
}

func TestSQLiteProbeHasDeadline(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	tmp := t.TempDir()
	// A process may be cancelled before its first write on a loaded host.
	// Deadline enforcement is independent of argument construction.
	fake := fixture(t, tmp, "sqlite3", "#!/bin/sh\nexec /bin/sleep 10\n")
	if err := os.Chmod(fake, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", tmp)
	_, err := queryCodexSQLite(filepath.Join(tmp, "fake.sqlite"), []string{"work's area"}, 456)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("query did not time out: %v", err)
	}
}

func TestRejectMissingOrInvalidTranscript(t *testing.T) {
	tmp := t.TempDir()
	root := filepath.Join(tmp, "projects", "repo")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	fixture(t, tmp, "escape.jsonl", "{}")
	if err := os.Mkdir(filepath.Join(root, "bad.jsonl"), 0700); err != nil {
		t.Fatal(err)
	}
	empty := fixture(t, root, "empty.jsonl", "")
	s := NewScan(DiscoverOptions{ClaudeHome: tmp})
	for _, id := range []string{"bad", "empty", "../escape", "../../escape"} {
		if _, ok, _ := s.ResolveForResume("claude", id, "", "", time.Time{}, nil); ok {
			t.Fatalf("accepted invalid Claude id %q", id)
		}
	}
	for _, path := range []string{tmp, empty} {
		if _, ok, _ := s.ResolveForResume("pi", path, "", "", time.Time{}, nil); ok {
			t.Fatalf("accepted invalid Pi path %q", path)
		}
	}
	if id, token := Prepare("pi", empty, "task", "@agent"); id != "" || token == "" {
		t.Fatalf("advertised unusable path: %q, token %q", id, token)
	}
}

func TestOneChatCannotIdentifyTwoConcurrentOpenCodePanes(t *testing.T) {
	dir := t.TempDir()
	start := time.Unix(1800000000, 0)
	end := start.Add(time.Minute)
	closed := PaneLifetime{Dir: dir, Started: start, Closed: end}
	live := PaneLifetime{Dir: dir, Started: start.Add(30 * time.Second)}
	for _, tc := range []struct {
		created       time.Time
		first, second bool
	}{
		{start.Add(10 * time.Second), true, false},
		{start.Add(40 * time.Second), false, false},
		{end.Add(time.Second), false, true},
	} {
		s := NewScan(DiscoverOptions{OpenCodePanes: []PaneLifetime{closed, live}, OpenCodeList: func() ([]byte, error) {
			return []byte(fmt.Sprintf(`[{"id":"only","directory":%q,"created":%d}]`, dir, tc.created.UnixMilli())), nil
		}})
		_, a := s.Discover("opencode", "", dir, closed.Started, nil)
		_, b := s.Discover("opencode", "", dir, live.Started, nil)
		if a != tc.first || b != tc.second {
			t.Fatalf("created at %v, owners %v/%v", tc.created, a, b)
		}
	}
}
