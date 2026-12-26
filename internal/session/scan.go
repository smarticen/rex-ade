package session

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Scan shares provider indexes within one reconciliation or restore. It is
// safe to use concurrently. A new scan rechecks even failed or empty probes.
type Scan struct {
	opts       DiscoverOptions
	minCreated int64 // The one-shot entry points can push this filter into SQL.
	codex      codexIndex
	openCode   struct {
		once     sync.Once
		sessions []openCodeSession
		panes    map[string][]PaneLifetime
	}
	claude struct {
		once sync.Once
		dirs []string
	}
}

func NewScan(opts DiscoverOptions) *Scan {
	opts.OpenCodePanes = slices.Clone(opts.OpenCodePanes)
	return &Scan{opts: opts}
}

func cutoff(started time.Time) int64 {
	if started.IsZero() {
		return 0
	}
	return started.Add(-5 * time.Second).Unix()
}

// Discover looks for a native conversation created for this particular pane.
func Discover(harness, token, dir string, started time.Time, exclude map[string]bool, opts DiscoverOptions) (string, bool) {
	s := NewScan(opts)
	s.minCreated = cutoff(started)
	return s.Discover(harness, token, dir, started, exclude)
}

// Discover applies the caller's current exclusions after consulting the
// shared index. A matching ID is never cached as an unconditional result.
func (s *Scan) Discover(harness, token, dir string, started time.Time, exclude map[string]bool) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(harness)) {
	case "codex":
		return s.discoverCodex(token, dir, started, exclude)
	case "opencode":
		return s.discoverOpenCode(dir, started, exclude)
	default:
		return "", false
	}
}

// ResolveForResume reports a usable session or a reason to launch fresh.
func ResolveForResume(harness, existing, token, dir string, started time.Time, exclude map[string]bool, opts DiscoverOptions) (string, bool, string) {
	s := NewScan(opts)
	s.minCreated = cutoff(started)
	return s.ResolveForResume(harness, existing, token, dir, started, exclude)
}

// ResolveForResume verifies preassigned files, then discovers IDs only for
// providers that need it. Explicit native IDs do not require a CLI lookup.
func (s *Scan) ResolveForResume(harness, existing, token, dir string, started time.Time, exclude map[string]bool) (string, bool, string) {
	name := strings.ToLower(strings.TrimSpace(harness))
	if existing != "" {
		if !s.opts.SkipVerify {
			switch name {
			case "claude", "claude-code", "claude_code":
				if !s.hasClaudeSession(existing) {
					return "", false, "no persisted claude conversation yet"
				}
			case "pi":
				if !persisted(existing) {
					return "", false, "no persisted pi session yet"
				}
			}
		}
		return existing, true, ""
	}
	if id, ok := s.Discover(name, token, dir, started, exclude); ok {
		return id, true, ""
	}
	switch name {
	case "codex":
		return "", false, "no matching codex rollout found"
	case "opencode":
		return "", false, "no unique opencode session found"
	case "pi":
		return "", false, "no session file recorded"
	default:
		return "", false, "no session id recorded"
	}
}

func persisted(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Size() > 0
}

func (s *Scan) hasClaudeSession(id string) bool {
	if strings.ContainsAny(id, "/\\") {
		return false
	}
	s.claude.once.Do(func() {
		home := s.opts.claudeHome()
		if home == "" {
			return
		}
		root := filepath.Join(home, "projects")
		s.claude.dirs = []string{root}
		entries, _ := os.ReadDir(root)
		for _, e := range entries {
			if e.IsDir() {
				s.claude.dirs = append(s.claude.dirs, filepath.Join(root, e.Name()))
			}
		}
	})
	for _, dir := range s.claude.dirs {
		if persisted(filepath.Join(dir, id+".jsonl")) {
			return true
		}
	}
	return false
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
