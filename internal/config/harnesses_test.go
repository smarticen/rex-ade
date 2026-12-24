package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func fakeLookPath(installed map[string]string) LookPathFunc {
	return func(file string) (string, error) {
		if p, ok := installed[file]; ok {
			return p, nil
		}
		return "", errors.New("not found")
	}
}

func TestDetectInstalledHarnesses(t *testing.T) {
	reg, err := LoadHarnessRegistry("", fakeLookPath(map[string]string{
		"codex":  "/usr/local/bin/codex",
		"claude": "/opt/homebrew/bin/claude",
		"pi":     "/usr/local/bin/pi",
	}))
	if err != nil {
		t.Fatalf("LoadHarnessRegistry failed: %v", err)
	}

	got := reg.InstalledNames()
	want := []string{"claude", "codex", "pi"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("InstalledNames() = %v, want %v", got, want)
	}

	st, err := reg.CheckInstalled("claude-code")
	if err != nil || !st.Installed || st.Harness.Name != "claude" {
		t.Fatalf("alias claude-code check failed: st=%+v err=%v", st, err)
	}

	if _, err := reg.BuildCommand("agy", "gemini-3-pro", "high", "auto"); err == nil {
		t.Fatalf("expected error for uninstalled harness agy")
	}

	if _, err := reg.BuildCommand("rm -rf /", "", "", ""); err == nil {
		t.Fatalf("expected whitelist rejection for unknown harness")
	}
}

func TestBuildCommandAndPermissionModes(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "harnesses.toml")
	custom := `
[harnesses.dsh]
bin = "dsh"
model_flag = "-m {model}"
reasoning_flag = "-r {reasoning}"
permission_full = "--yolo"
`
	if err := os.WriteFile(cfgPath, []byte(custom), 0o644); err != nil {
		t.Fatal(err)
	}

	reg, err := LoadHarnessRegistry(cfgPath, fakeLookPath(map[string]string{
		"codex":    "/usr/local/bin/codex",
		"claude":   "/usr/local/bin/claude",
		"dsh":      "/usr/local/bin/dsh",
		"opencode": "/usr/local/bin/opencode",
	}))
	if err != nil {
		t.Fatalf("LoadHarnessRegistry failed: %v", err)
	}

	// Codex full (default) vs auto vs readonly
	fullArgv, err := reg.BuildCommand("codex", "gpt-5.3-codex", "xhigh", "full")
	if err != nil {
		t.Fatal(err)
	}
	wantFull := []string{"codex", "-m", "gpt-5.3-codex", "-c", "model_reasoning_effort=xhigh", "--dangerously-bypass-approvals-and-sandbox"}
	if !reflect.DeepEqual(fullArgv, wantFull) {
		t.Fatalf("codex full = %v, want %v", fullArgv, wantFull)
	}

	autoArgv, err := reg.BuildCommand("codex", "gpt-5.3-codex", "high", "auto")
	if err != nil {
		t.Fatal(err)
	}
	wantAuto := []string{"codex", "-m", "gpt-5.3-codex", "-c", "model_reasoning_effort=high", "--full-auto"}
	if !reflect.DeepEqual(autoArgv, wantAuto) {
		t.Fatalf("codex auto = %v, want %v", autoArgv, wantAuto)
	}

	// Claude full -> --dangerously-skip-permissions
	claudeFull, err := reg.BuildCommand("claude", "claude-sonnet-4-6", "medium", "full")
	if err != nil {
		t.Fatal(err)
	}
	wantClaudeFull := []string{"claude", "--model", "claude-sonnet-4-6", "--effort", "medium", "--dangerously-skip-permissions"}
	if !reflect.DeepEqual(claudeFull, wantClaudeFull) {
		t.Fatalf("claude full = %v, want %v", claudeFull, wantClaudeFull)
	}

	// Custom TOML permission_full on dsh
	dshArgv, err := reg.BuildCommand("dsh", "deepseek-r1", "high", "full")
	if err != nil {
		t.Fatal(err)
	}
	wantDsh := []string{"dsh", "-m", "deepseek-r1", "-r", "high", "--yolo"}
	if !reflect.DeepEqual(dshArgv, wantDsh) {
		t.Fatalf("dsh full = %v, want %v", dshArgv, wantDsh)
	}
}

func TestBuildCommandWithSilentContext(t *testing.T) {
	reg, err := LoadHarnessRegistry("", fakeLookPath(map[string]string{
		"codex":  "/usr/local/bin/codex",
		"claude": "/usr/local/bin/claude",
		"pi":     "/usr/local/bin/pi",
	}))
	if err != nil {
		t.Fatal(err)
	}

	ctxText := "[rex-ade] role=@architect team=/tmp/team.md"
	ctxFile := "/tmp/ctx.md"

	codexArgv, err := reg.BuildCommandWithContext("codex", "gpt-5.3-codex", "high", "full", ctxText, ctxFile)
	if err != nil {
		t.Fatal(err)
	}
	wantCodex := []string{
		"codex", "-m", "gpt-5.3-codex",
		"-c", "model_reasoning_effort=high",
		"--dangerously-bypass-approvals-and-sandbox",
		"-c", `developer_instructions="[rex-ade] role=@architect team=/tmp/team.md"`,
	}
	if !reflect.DeepEqual(codexArgv, wantCodex) {
		t.Fatalf("codex argv = %#v, want %#v", codexArgv, wantCodex)
	}

	claudeArgv, err := reg.BuildCommandWithContext("claude", "claude-sonnet-4-6", "medium", "auto", ctxText, ctxFile)
	if err != nil {
		t.Fatal(err)
	}
	wantClaude := []string{
		"claude", "--model", "claude-sonnet-4-6",
		"--effort", "medium",
		"--permission-mode", "acceptEdits",
		"--append-system-prompt-file", ctxFile,
	}
	if !reflect.DeepEqual(claudeArgv, wantClaude) {
		t.Fatalf("claude argv = %#v, want %#v", claudeArgv, wantClaude)
	}

	piArgv, err := reg.BuildCommandWithContext("pi", "default", "medium", "auto", ctxText, ctxFile)
	if err != nil {
		t.Fatal(err)
	}
	wantPi := []string{"pi", "--thinking", "medium", "--append-system-prompt", ctxText}
	if !reflect.DeepEqual(piArgv, wantPi) {
		t.Fatalf("pi argv = %#v, want %#v", piArgv, wantPi)
	}
}
