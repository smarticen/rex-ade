package session

import (
	"context"
	"encoding/json"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// PaneLifetime identifies a possible owner of an unbound OpenCode chat.
// A zero close time means the tab has not been observed closed.
type PaneLifetime struct {
	Dir             string
	Started, Closed time.Time
}

type openCodeSession struct {
	id, dir string
	created time.Time
}

// OpenCode has no per-pane correlation token. A recency ranking alone can
// switch two simultaneous roles to one another's conversations.
func (s *Scan) discoverOpenCode(dir string, started time.Time, exclude map[string]bool) (string, bool) {
	if dir == "" || started.IsZero() {
		return "", false
	}
	s.openCode.once.Do(func() {
		s.openCode.sessions = listOpenCode(s.opts.OpenCodeBin, s.opts.OpenCodeList)
		s.openCode.panes = make(map[string][]PaneLifetime)
		for _, p := range s.opts.OpenCodePanes {
			work := cleanAbs(p.Dir)
			s.openCode.panes[work] = append(s.openCode.panes[work], p)
		}
	})
	dir = cleanAbs(dir)
	earliest := started.Add(-5 * time.Second)
	match := ""
	for _, row := range s.openCode.sessions {
		if row.dir != dir || row.created.Before(earliest) || exclude[row.id] {
			continue
		}
		if !uniqueOwner(s.openCode.panes[dir], row.created, started) {
			continue
		}
		if match != "" && match != row.id {
			return "", false
		}
		match = row.id
	}
	return match, match != ""
}

// Uniqueness must hold in both directions. Two roles can have one
// conversation between them if only one role has started talking.
func uniqueOwner(panes []PaneLifetime, created, started time.Time) bool {
	if len(panes) == 0 {
		return true // standalone provider lookup
	}
	found := false
	for _, p := range panes {
		if created.Before(p.Started.Add(-5*time.Second)) || !p.Closed.IsZero() && created.After(p.Closed) {
			continue
		}
		if found || !p.Started.Equal(started) {
			return false
		}
		found = true
	}
	return found
}

func listOpenCode(bin string, list func() ([]byte, error)) []openCodeSession {
	if bin == "" {
		bin = "opencode"
	}
	if list == nil {
		list = func() ([]byte, error) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			return exec.CommandContext(ctx, bin, "session", "list", "--format", "json").Output()
		}
	}
	raw, err := list()
	if err != nil {
		return nil
	}
	type entry struct {
		ID, Directory, Cwd, Path string
		Created                  json.RawMessage `json:"created"`
		CreatedAt                json.RawMessage `json:"created_at"`
		Time                     struct {
			Created json.RawMessage `json:"created"`
		}
	}
	var entries []entry
	if json.Unmarshal(raw, &entries) != nil {
		var envelope struct{ Sessions []entry }
		if json.Unmarshal(raw, &envelope) != nil {
			return nil
		}
		entries = envelope.Sessions
	}
	var sessions []openCodeSession
	for _, e := range entries {
		dir := e.Directory
		if dir == "" {
			dir = e.Cwd
		}
		if dir == "" {
			dir = e.Path
		}
		created := creationTime(e.Time.Created, e.Created, e.CreatedAt)
		if e.ID == "" || dir == "" || created.IsZero() {
			continue
		}
		sessions = append(sessions, openCodeSession{e.ID, cleanAbs(dir), created})
	}
	return sessions
}

// Never substitute "updated": an old conversation may just have been edited.
func creationTime(values ...json.RawMessage) time.Time {
	for _, raw := range values {
		value := strings.Trim(string(raw), `"`)
		if n, err := strconv.ParseInt(value, 10, 64); err == nil && n > 0 {
			if n >= 1e12 {
				return time.UnixMilli(n)
			}
			return time.Unix(n, 0)
		}
		if t, err := time.Parse(time.RFC3339Nano, value); err == nil {
			return t
		}
	}
	return time.Time{}
}
