// Package display translates stored identifiers into terminal-safe labels.
// Labels are presentation only. Actions and searches always retain the real ID.
package display

import (
	"cmp"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/terminal"
)

const windowPattern = `(?i)^window-[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}`

var (
	windowName = regexp.MustCompile(windowPattern + "$")
	// A second saved task may reuse a Rex window ID with a numeric suffix.
	windowID = regexp.MustCompile(windowPattern + `(-[0-9]{1,4})?$`)
)

// AutomaticName includes migrated tasks named after an earlier window.
// User-supplied names, even ones like "window-layout", remain intact.
func AutomaticName(t *state.Task) bool {
	if t == nil {
		return false
	}
	name := strings.TrimSpace(terminal.Clean(t.Name))
	return (name == "" || name == t.ID || windowName.MatchString(name)) && (t.ID == "" || strings.HasPrefix(t.ID, "window-"))
}

// TaskTitle stays inside a project. An unnamed tab has no stored subject.
// Use only its saved workspace and roster, never prompts, agent results or
// guessed conversation names. Keep the time outside the title.
func TaskTitle(t *state.Task) string {
	return TaskTitleWithin(t, 0)
}

// TaskTitleWithin shortens only a generated roster, never an explicit
// title, worktree name, or individual alias. Zero keeps the full roster.
func TaskTitleWithin(t *state.Task, width int) string {
	if !AutomaticName(t) {
		return TaskName(t)
	}
	if t.WorkDir != "" && filepath.Clean(t.WorkDir) != filepath.Clean(t.Root) {
		if leaf := ProjectName(t.WorkDir, ""); leaf != "" && !windowName.MatchString(leaf) {
			return leaf
		}
	}
	var lead string
	var peers []string
	for _, pane := range t.ResumablePanes(false) {
		alias := strings.TrimSpace(terminal.Clean(cmp.Or(pane.Alias, pane.Member)))
		if !pane.Lead {
			if !pane.Closed && alias != "" {
				peers = append(peers, alias)
			}
			continue
		}
		lead = HarnessName(pane.Harness)
		if alias != "" && !strings.EqualFold(strings.TrimPrefix(alias, "@"), "lead") {
			lead = alias
		}
	}
	if len(peers) != 0 {
		n := min(len(peers), 2)
		label := strings.Join(peers[:n], " · ")
		if len(peers) > n {
			label += fmt.Sprintf(" +%d", len(peers)-n)
		}
		if n > 1 && width > 0 && terminal.Width(label) > width {
			return fmt.Sprintf("%s +%d", peers[0], len(peers)-1)
		}
		return label
	}
	return cmp.Or(lead, "Untitled")
}

// HarnessName retains custom tool names as entered.
func HarnessName(name string) string {
	name = strings.TrimSpace(terminal.Clean(name))
	switch strings.ToLower(name) {
	case "codex":
		return "Codex"
	case "claude":
		return "Claude"
	case "opencode":
		return "OpenCode"
	case "gemini":
		return "Gemini"
	}
	return name
}

// TaskTime is the activity time. Renaming saved work does not move it ahead
// of a more recently closed tab.
func TaskTime(t *state.Task) time.Time {
	if t == nil {
		return time.Time{}
	}
	if t.Status != state.TaskStatusActive && !t.ClosedAt.IsZero() {
		return t.ClosedAt
	}
	if !t.UpdatedAt.IsZero() {
		return t.UpdatedAt
	}
	return t.CreatedAt
}

// LabelTime distinguishes unnamed tabs closed together in one refresh.
func LabelTime(t *state.Task) time.Time {
	if AutomaticName(t) && !t.CreatedAt.IsZero() {
		return t.CreatedAt
	}
	return TaskTime(t)
}

// CompactStamp always keeps the minute if it fits.
func CompactStamp(t *state.Task, width int) string {
	at := LabelTime(t)
	if at.IsZero() {
		return ""
	}
	at = at.Local()
	for _, layout := range []string{"Jan 2 15:04", "15:04"} {
		if stamp := at.Format(layout); len(stamp) <= width {
			return stamp
		}
	}
	return terminal.Clip(at.Format("1504"), width)
}

// TaskName is used where there is no surrounding project heading.
func TaskName(t *state.Task) string {
	if t == nil {
		return ""
	}
	name := strings.TrimSpace(terminal.Clean(t.Name))
	if name != "" && name != t.ID && !windowName.MatchString(name) {
		return name
	}
	id := terminal.Clean(t.ID)
	if id != "" && !strings.HasPrefix(id, "window-") {
		return id
	}
	if project := ProjectName(t.Root, ""); project != "" {
		return project
	}
	if id := ShortID(id); id != "" {
		return id
	}
	return "Task"
}

func ProjectName(root, fallback string) string {
	name := filepath.Base(root)
	if name == "" || name == "." || name == string(filepath.Separator) {
		name = fallback
	}
	return terminal.Clean(name)
}

// ShortID is a hint, never a unique key.
func ShortID(id string) string {
	return terminal.Clip(strings.TrimPrefix(terminal.Clean(id), "window-"), 8)
}

// IDHints returns the shortest unambiguous hints for otherwise equal rows.
// The date prefix common to time-ordered window IDs rarely helps recognition.
// All hints are taken from the ID, so the visible characters also work in /.
func IDHints(ids []string) []string {
	clean := make([]string, len(ids))
	windows := true
	for i, id := range ids {
		clean[i] = terminal.Clean(id)
		windows = windows && windowID.MatchString(clean[i])
	}
	hints := make([]string, len(ids))
	unique := func(extract func(string) string) bool {
		seen := make(map[string]bool, len(ids))
		for i, id := range clean {
			hint := extract(id)
			if hint == "" || seen[hint] {
				return false
			}
			hints[i] = hint
			seen[hint] = true
		}
		return true
	}
	if windows {
		// Try four hex digits at a time, skipping the hyphens in a UUID.
		// Prefer the end of the time prefix, then the random tail.
		for _, offset := range []int{4, 32, 9, 14, 19, 24, 28} {
			start := len("window-") + offset
			if unique(func(id string) string { return id[start : start+4] }) {
				return hints
			}
		}
		// Reused windows carry a numeric suffix. Keep both hints the
		// same width when the last four characters already distinguish them.
		if unique(func(id string) string { return id[len(id)-4:] }) ||
			unique(func(id string) string { return id[len("window-")+32:] }) {
			return hints
		}
	}
	if unique(ShortID) || unique(func(id string) string { return terminal.Tail(id, 9) }) {
		return hints
	}
	return clean
}
