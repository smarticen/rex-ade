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

func TestDefaultTeamAndRoundTrip(t *testing.T) {
	reg, err := config.LoadHarnessRegistry("", mockLookPath("codex", "claude"))
	if err != nil {
		t.Fatal(err)
	}

	tm, err := DefaultTeam(reg)
	if err != nil {
		t.Fatalf("DefaultTeam failed: %v", err)
	}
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
	reg, _ := config.LoadHarnessRegistry("", mockLookPath("codex"))
	tm, _ := DefaultTeam(reg)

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
