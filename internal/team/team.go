package team

import (
	"maps"
	"slices"
)

// LayoutConfig controls pane concurrency, workflow board, and worktree defaults for a project's ADE session.
type LayoutConfig struct {
	Mode            string // "sidebar" (default) | "tabs"
	MaxPanes        int    // max concurrent sidebar worker panes (default 3)
	DefaultWorktree bool   // whether new tasks create git worktrees by default
	Board           *bool  // nil defaults to true (show leftmost workflow pane on start)
	BoardRatio      int    // width percentage of leftmost workflow pane (0 defaults to 16; range 10..45)
}

// ShowBoard reports whether rex-ade start should open the leftmost collaboration workflow pane.
func (l LayoutConfig) ShowBoard() bool {
	if l.Board == nil {
		return true
	}
	return *l.Board
}

// EffectiveBoardRatio returns the workflow pane width percentage, defaulting to 16.
func (l LayoutConfig) EffectiveBoardRatio() int {
	if l.BoardRatio <= 0 {
		return 16
	}
	return l.BoardRatio
}

// Member defines a configurable agent role in team.md.
type Member struct {
	Name       string
	Harness    string // must be registered in harnesses.toml & installed locally
	Model      string
	Reasoning  string // low | medium | high | xhigh
	Permission string // native | readonly | auto | full | collaborate
	Lifecycle  string // teammate | ephemeral
	Worktree   string // inherit | isolated
	Repo       string // optional relative sub-repo path in multi-repo workspaces (e.g. "backend")
	Readonly   bool   // review-only role instruction independent of CLI permissions
	Role       string
}

// Team represents a parsed local team.md (YAML frontmatter + Markdown collaboration protocol).
type Team struct {
	Version  int
	Layout   LayoutConfig
	Lead     string
	Members  map[string]Member
	Workflow []WorkflowStep
	Body     string // Markdown collaboration guidelines readable by lead & worker agents
	source   *document
}

func (t *Team) memberNames() []string {
	return slices.Sorted(maps.Keys(t.Members))
}
