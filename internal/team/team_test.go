package team

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/smarticen/rex-ade/internal/config"
)

func mockLookPath(bins ...string) config.LookPathFunc {
	m := map[string]bool{}
	for _, b := range bins {
		m[b] = true
	}
	return func(file string) (string, error) {
		if m[file] {
			return "/usr/local/bin/" + file, nil
		}
		return "", errors.New("not found")
	}
}

func sampleTeam() *Team {
	return &Team{
		Version: 1,
		Layout: LayoutConfig{
			Mode:            "sidebar",
			MaxPanes:        3,
			DefaultWorktree: false,
			BoardRatio:      16,
		},
		Lead: "architect",
		Members: map[string]Member{
			"architect": {
				Name:       "architect",
				Harness:    "codex",
				Model:      "gpt-5.3-codex",
				Reasoning:  "high",
				Permission: "full",
				Lifecycle:  "teammate",
				Worktree:   "inherit",
				Role:       "Coordinator",
			},
			"coder": {
				Name:       "coder",
				Harness:    "claude",
				Model:      "claude-sonnet-4-6",
				Reasoning:  "medium",
				Permission: "full",
				Lifecycle:  "ephemeral",
				Worktree:   "inherit",
				Role:       "Implementation",
			},
			"reviewer": {
				Name:       "reviewer",
				Harness:    "codex",
				Model:      "gpt-5.3-codex",
				Reasoning:  "high",
				Permission: "full",
				Lifecycle:  "ephemeral",
				Worktree:   "inherit",
				Readonly:   true,
				Role:       "Review",
			},
		},
		Workflow: []WorkflowStep{
			{From: "user", To: "architect", Label: "requirements & delivery"},
			{From: "architect", To: "coder", Label: "assign & scope"},
			{From: "architect", To: "reviewer", Label: "review criteria"},
			{From: "coder", To: "reviewer", Bidirectional: true, Label: "discuss & review"},
			{From: "reviewer", To: "architect", Label: "review verdict"},
		},
		Body: "# 团队协作协议\n- Follow explicit task ownership.\n",
	}
}

func TestTeamRoundTrip(t *testing.T) {
	reg, err := config.LoadHarnessRegistry("", mockLookPath("codex", "claude"))
	if err != nil {
		t.Fatal(err)
	}

	tm := sampleTeam()
	if issues := tm.Validate(reg); len(issues) != 0 {
		t.Fatalf("expected 0 validation issues, got %v", issues)
	}

	rendered := tm.Render()
	parsed, err := Parse(rendered)
	if err != nil {
		t.Fatalf("Parse(Render()) failed: %v", err)
	}
	if parsed.Lead != "architect" || parsed.Members["coder"].Harness != "claude" {
		t.Fatalf("round-trip mismatch: %+v", parsed)
	}
	if !strings.Contains(parsed.Body, "团队协作协议") {
		t.Fatalf("body lost during round-trip")
	}
}

func TestValidateRejectsUninstalledHarness(t *testing.T) {
	reg, _ := config.LoadHarnessRegistry("", mockLookPath("codex"))
	doc := `---
version: 1
layout:
  mode: sidebar
  max_panes: 3
lead: architect
members:
  architect:
    harness: codex
    model: gpt-5.3-codex
    reasoning: high
    lifecycle: teammate
  docs:
    harness: agy
    model: gemini-3-pro
    reasoning: low
    lifecycle: ephemeral
---

# Protocol
Use codex and agy.
`
	tm, err := Parse(doc)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	issues := tm.Validate(reg)
	if len(issues) != 1 || !strings.Contains(issues[0].Message, "not installed locally") {
		t.Fatalf("expected uninstalled harness error for agy, got %v", issues)
	}
}

func TestSnapshotAndUndo(t *testing.T) {
	tmp := t.TempDir()
	paths := config.NewPaths(filepath.Join(tmp, "cfg"), filepath.Join(tmp, "state"))
	tm := sampleTeam()

	teamFile := filepath.Join(paths.TeamsDir, "demo-123456.md")
	if err := SaveWithSnapshot(paths, "demo-123456", teamFile, tm); err != nil {
		t.Fatal(err)
	}

	// Simulate lead agent modifying team.md
	tm.Members["coder"] = Member{
		Name:      "coder",
		Harness:   "codex",
		Model:     "gpt-5.3-codex",
		Reasoning: "xhigh",
		Lifecycle: "ephemeral",
	}
	if err := SaveWithSnapshot(paths, "demo-123456", teamFile, tm); err != nil {
		t.Fatal(err)
	}

	if _, err := Undo(paths, "demo-123456", teamFile); err != nil {
		t.Fatalf("Undo failed: %v", err)
	}
	restored, err := Load(teamFile)
	if err != nil {
		t.Fatal(err)
	}
	if restored.Members["coder"].Reasoning != "medium" {
		t.Fatalf("expected reasoning restored to medium, got %q", restored.Members["coder"].Reasoning)
	}
}

func TestWorkflowRoundTripAndLayoutBoard(t *testing.T) {
	tm := sampleTeam()
	if tm.Layout.EffectiveBoardRatio() != 16 || !tm.Layout.ShowBoard() {
		t.Fatalf("unexpected default board config: %+v", tm.Layout)
	}
	if len(tm.Workflow) != 5 {
		t.Fatalf("expected 5 workflow steps, got %d", len(tm.Workflow))
	}
	parsed, err := Parse(tm.Render())
	if err != nil {
		t.Fatalf("Parse(Render()) failed: %v", err)
	}
	if parsed.Layout.BoardRatio != 16 || !parsed.Layout.ShowBoard() {
		t.Fatalf("board layout lost on round-trip: %+v", parsed.Layout)
	}
	if len(parsed.Workflow) != len(tm.Workflow) {
		t.Fatalf("workflow count mismatch: got %d want %d", len(parsed.Workflow), len(tm.Workflow))
	}
	for i := range tm.Workflow {
		if parsed.Workflow[i] != tm.Workflow[i] {
			t.Fatalf("workflow[%d] mismatch: got %+v want %+v", i, parsed.Workflow[i], tm.Workflow[i])
		}
	}

	boardOff := false
	parsed.Layout.Board = &boardOff
	reparsed, err := Parse(parsed.Render())
	if err != nil {
		t.Fatal(err)
	}
	if reparsed.Layout.ShowBoard() {
		t.Fatalf("expected board=false after round-trip")
	}
}

func TestWorkflowArrowAndStructuredParsing(t *testing.T) {
	doc := `---
version: 1
layout:
  mode: sidebar
  max_panes: 3
  board_ratio: 24
lead: architect
members:
  architect:
    harness: codex
    role: Lead
  coder:
    harness: codex
    role: Dev
  reviewer:
    harness: codex
    role: Audit
workflow:
  - user -> @architect
  - "@architect → @coder: scope: v1"
  - coder ↔ reviewer | edge cases
  - from: @reviewer
    to: architect
    via: verdict
  - from: architect
    to: coder
    mode: bidirectional
    note: sync
  - architect -> all: status
---

# Notes
`
	tm, err := Parse(doc)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	reg, _ := config.LoadHarnessRegistry("", mockLookPath("codex"))
	if issues := tm.Validate(reg); len(issues) != 0 {
		t.Fatalf("expected valid workflow, got %v", issues)
	}
	want := []WorkflowStep{
		{From: "user", To: "architect"},
		{From: "architect", To: "coder", Label: "scope: v1"},
		{From: "coder", To: "reviewer", Bidirectional: true, Label: "edge cases"},
		{From: "reviewer", To: "architect", Label: "verdict"},
		{From: "architect", To: "coder", Bidirectional: true, Label: "sync"},
		{From: "architect", To: "all", Label: "status"},
	}
	if len(tm.Workflow) != len(want) {
		t.Fatalf("got %d steps, want %d: %+v", len(tm.Workflow), len(want), tm.Workflow)
	}
	for i := range want {
		if tm.Workflow[i] != want[i] {
			t.Fatalf("step[%d] = %+v, want %+v", i, tm.Workflow[i], want[i])
		}
	}
}

func TestWorkflowValidationAndFallback(t *testing.T) {
	reg, _ := config.LoadHarnessRegistry("", mockLookPath("codex"))
	doc := `---
version: 1
layout:
  mode: sidebar
  max_panes: 3
  board_ratio: 60
lead: architect
members:
  architect:
    harness: codex
  coder:
    harness: codex
  reviewer:
    harness: codex
workflow:
  - ghost -> coder
  - coder -> coder
  - architect <-> all
  - all -> coder
---
`
	tm, err := Parse(doc)
	if err != nil {
		t.Fatal(err)
	}
	issues := tm.Validate(reg)
	joined := ""
	for _, iss := range issues {
		joined += iss.String() + "\n"
	}
	for _, want := range []string{"layout.board_ratio", "ghost", "self-loop", "bidirectional workflow cannot target 'all'", "'all' cannot be a workflow source"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected validation issue containing %q, got:\n%s", want, joined)
		}
	}

	tm.Workflow = nil
	steps, inferred := tm.EffectiveWorkflow()
	if !inferred || len(steps) != 3 {
		t.Fatalf("expected 3 inferred steps, got inferred=%t steps=%+v", inferred, steps)
	}
	if steps[0].From != "user" || steps[0].To != "architect" || steps[1].From != "architect" || steps[1].To != "coder" || steps[2].From != "architect" || steps[2].To != "reviewer" {
		t.Fatalf("unexpected inferred workflow: %+v", steps)
	}
}
