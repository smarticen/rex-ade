package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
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
		"agy":      "/usr/local/bin/agy",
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

	// Agy uses --effort, --mode plan/auto, and omits --model for default
	agyFull, err := reg.BuildCommand("agy", "", "high", "full")
	if err != nil {
		t.Fatal(err)
	}
	wantAgyFull := []string{"agy", "--effort", "high", "--dangerously-skip-permissions"}
	if !reflect.DeepEqual(agyFull, wantAgyFull) {
		t.Fatalf("agy full = %v, want %v", agyFull, wantAgyFull)
	}

	agyAuto, err := reg.BuildCommand("agy", "gemini-4-neon-high", "medium", "auto")
	if err != nil {
		t.Fatal(err)
	}
	wantAgyAuto := []string{"agy", "--model", "gemini-4-neon-high", "--effort", "medium", "--mode", "auto"}
	if !reflect.DeepEqual(agyAuto, wantAgyAuto) {
		t.Fatalf("agy auto = %v, want %v", agyAuto, wantAgyAuto)
	}

	agyReadonly, err := reg.BuildCommand("agy", "default", "low", "readonly")
	if err != nil {
		t.Fatal(err)
	}
	wantAgyReadonly := []string{"agy", "--effort", "low", "--mode", "plan"}
	if !reflect.DeepEqual(agyReadonly, wantAgyReadonly) {
		t.Fatalf("agy readonly = %v, want %v", agyReadonly, wantAgyReadonly)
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

func TestBuildCommandWithSessionAndResume(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "harnesses.toml")
	custom := `
[harnesses.dsh]
bin = "dsh"
session_id_flag = "--sid {session_id}"
resume_flag = "--continue-id {session_id}"
`
	if err := os.WriteFile(cfgPath, []byte(custom), 0o644); err != nil {
		t.Fatal(err)
	}

	reg, err := LoadHarnessRegistry(cfgPath, fakeLookPath(map[string]string{
		"codex":    "/usr/local/bin/codex",
		"claude":   "/usr/local/bin/claude",
		"pi":       "/usr/local/bin/pi",
		"opencode": "/usr/local/bin/opencode",
		"agy":      "/usr/local/bin/agy",
		"dsh":      "/usr/local/bin/dsh",
	}))
	if err != nil {
		t.Fatal(err)
	}

	// New Claude session with pre-assigned UUID
	claudeNew, err := reg.BuildCommandWithOptions(CommandOptions{
		Harness:     "claude",
		Model:       "claude-sonnet-4-6",
		Reasoning:   "medium",
		Permission:  "full",
		ContextFile: "/tmp/ctx.md",
		SessionID:   "11111111-2222-4333-8444-555555555555",
	})
	if err != nil {
		t.Fatal(err)
	}
	wantClaudeNew := []string{
		"claude", "--model", "claude-sonnet-4-6", "--effort", "medium",
		"--dangerously-skip-permissions", "--append-system-prompt-file", "/tmp/ctx.md",
		"--session-id", "11111111-2222-4333-8444-555555555555",
	}
	if !reflect.DeepEqual(claudeNew, wantClaudeNew) {
		t.Fatalf("claude new = %#v, want %#v", claudeNew, wantClaudeNew)
	}

	// Resume Claude
	claudeResume, err := reg.BuildCommandWithOptions(CommandOptions{
		Harness:    "claude",
		Model:      "claude-sonnet-4-6",
		Reasoning:  "medium",
		Permission: "full",
		SessionID:  "11111111-2222-4333-8444-555555555555",
		Resume:     true,
	})
	if err != nil {
		t.Fatal(err)
	}
	wantClaudeResume := []string{
		"claude", "--resume", "11111111-2222-4333-8444-555555555555",
		"--model", "claude-sonnet-4-6", "--effort", "medium",
		"--dangerously-skip-permissions",
	}
	if !reflect.DeepEqual(claudeResume, wantClaudeResume) {
		t.Fatalf("claude resume = %#v, want %#v", claudeResume, wantClaudeResume)
	}

	// New Pi session with explicit file path
	piNew, err := reg.BuildCommandWithOptions(CommandOptions{
		Harness:    "pi",
		Model:      "default",
		Reasoning:  "medium",
		Permission: "auto",
		SessionID:  "/tmp/pi-sess.jsonl",
	})
	if err != nil {
		t.Fatal(err)
	}
	wantPiNew := []string{"pi", "--thinking", "medium", "--session", "/tmp/pi-sess.jsonl"}
	if !reflect.DeepEqual(piNew, wantPiNew) {
		t.Fatalf("pi new = %#v, want %#v", piNew, wantPiNew)
	}

	// Resume Pi
	piResume, err := reg.BuildCommandWithOptions(CommandOptions{
		Harness:    "pi",
		Model:      "default",
		Reasoning:  "medium",
		Permission: "auto",
		SessionID:  "/tmp/pi-sess.jsonl",
		Resume:     true,
	})
	if err != nil {
		t.Fatal(err)
	}
	wantPiResume := []string{"pi", "--session", "/tmp/pi-sess.jsonl", "--thinking", "medium"}
	if !reflect.DeepEqual(piResume, wantPiResume) {
		t.Fatalf("pi resume = %#v, want %#v", piResume, wantPiResume)
	}

	// Codex resume full, auto (mapped without --full-auto), readonly, collaborate
	codexFull, err := reg.BuildCommandWithOptions(CommandOptions{
		Harness:    "codex",
		Model:      "gpt-5.3-codex",
		Reasoning:  "high",
		Permission: "full",
		SessionID:  "01a2a7a5-d31f-77a3-8dc7-062ae4656873",
		Resume:     true,
	})
	if err != nil {
		t.Fatal(err)
	}
	wantCodexFull := []string{
		"codex", "resume", "-m", "gpt-5.3-codex", "-c", "model_reasoning_effort=high",
		"--dangerously-bypass-approvals-and-sandbox", "01a2a7a5-d31f-77a3-8dc7-062ae4656873",
	}
	if !reflect.DeepEqual(codexFull, wantCodexFull) {
		t.Fatalf("codex full resume = %#v, want %#v", codexFull, wantCodexFull)
	}

	codexAuto, err := reg.BuildCommandWithOptions(CommandOptions{
		Harness:    "codex",
		Model:      "gpt-5.3-codex",
		Reasoning:  "high",
		Permission: "auto",
		SessionID:  "01a2a7a5-d31f-77a3-8dc7-062ae4656873",
		Resume:     true,
	})
	if err != nil {
		t.Fatal(err)
	}
	wantCodexAuto := []string{
		"codex", "resume", "-m", "gpt-5.3-codex", "-c", "model_reasoning_effort=high",
		"--sandbox", "workspace-write", "--ask-for-approval", "on-request",
		"01a2a7a5-d31f-77a3-8dc7-062ae4656873",
	}
	if !reflect.DeepEqual(codexAuto, wantCodexAuto) {
		t.Fatalf("codex auto resume = %#v, want %#v", codexAuto, wantCodexAuto)
	}

	codexRO, err := reg.BuildCommandWithOptions(CommandOptions{
		Harness:    "codex",
		Model:      "gpt-5.3-codex",
		Reasoning:  "high",
		Permission: "readonly",
		SessionID:  "01a2a7a5-d31f-77a3-8dc7-062ae4656873",
		Resume:     true,
	})
	if err != nil {
		t.Fatal(err)
	}
	wantCodexRO := []string{
		"codex", "resume", "-m", "gpt-5.3-codex", "-c", "model_reasoning_effort=high",
		"--sandbox", "read-only", "01a2a7a5-d31f-77a3-8dc7-062ae4656873",
	}
	if !reflect.DeepEqual(codexRO, wantCodexRO) {
		t.Fatalf("codex readonly resume = %#v, want %#v", codexRO, wantCodexRO)
	}

	codexCollab, err := reg.BuildCommandWithOptions(CommandOptions{
		Harness:    "codex",
		Model:      "gpt-5.3-codex",
		Reasoning:  "high",
		Permission: "collaborate",
		SessionID:  "01a2a7a5-d31f-77a3-8dc7-062ae4656873",
		Resume:     true,
	})
	if err != nil {
		t.Fatal(err)
	}
	wantCodexCollab := []string{
		"codex", "resume", "-m", "gpt-5.3-codex", "-c", "model_reasoning_effort=high",
		"--ask-for-approval", "never", "--sandbox", "workspace-write",
		"-c", "sandbox_workspace_write.network_access=true",
		"01a2a7a5-d31f-77a3-8dc7-062ae4656873",
	}
	if !reflect.DeepEqual(codexCollab, wantCodexCollab) {
		t.Fatalf("codex collaborate resume = %#v, want %#v", codexCollab, wantCodexCollab)
	}

	// OpenCode & Agy & TOML-overridden dsh resume
	ocResume, err := reg.BuildCommandWithOptions(CommandOptions{
		Harness: "opencode", Model: "default", Reasoning: "medium", Permission: "full",
		SessionID: "ses_abc", Resume: true,
	})
	if err != nil || !reflect.DeepEqual(ocResume, []string{"opencode", "-s", "ses_abc", "--reasoning", "medium", "--auto"}) {
		t.Fatalf("opencode resume = %#v err=%v", ocResume, err)
	}

	agyResume, err := reg.BuildCommandWithOptions(CommandOptions{
		Harness: "agy", Model: "gemini-3-pro", Reasoning: "high", Permission: "full",
		SessionID: "conv_123", Resume: true,
	})
	if err != nil || !reflect.DeepEqual(agyResume, []string{"agy", "--resume", "conv_123", "--model", "gemini-3-pro", "--effort", "high", "--dangerously-skip-permissions"}) {
		t.Fatalf("agy resume = %#v err=%v", agyResume, err)
	}

	dshResume, err := reg.BuildCommandWithOptions(CommandOptions{
		Harness: "dsh", Model: "deepseek-reasoner", Reasoning: "high", Permission: "auto",
		SessionID: "dsh_999", Resume: true,
	})
	if err != nil || !reflect.DeepEqual(dshResume, []string{"dsh", "--continue-id", "dsh_999", "--model", "deepseek-reasoner", "--reasoning", "high"}) {
		t.Fatalf("dsh resume = %#v err=%v", dshResume, err)
	}

	// Missing session ID error
	if _, err := reg.BuildCommandWithOptions(CommandOptions{Harness: "claude", Resume: true}); err == nil {
		t.Fatal("expected error when resuming without session ID")
	}

	// Built-in dsh without resume override fails cleanly
	defaultReg, err := LoadHarnessRegistry("", fakeLookPath(map[string]string{"dsh": "/usr/local/bin/dsh"}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := defaultReg.BuildCommandWithOptions(CommandOptions{Harness: "dsh", SessionID: "dsh_1", Resume: true}); err == nil {
		t.Fatal("expected error for harness without resume command")
	}
}

func TestHarnessSupportsSteerAndTOMLOverride(t *testing.T) {
	defaultReg, err := LoadHarnessRegistry("", fakeLookPath(map[string]string{}))
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{
		"codex":    true,
		"claude":   true,
		"pi":       true,
		"agy":      false,
		"dsh":      false,
		"opencode": false,
	} {
		if got := defaultReg.SupportsSteer(name); got != want {
			t.Fatalf("SupportsSteer(%q) = %v, want %v", name, got, want)
		}
	}

	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "harnesses.toml")
	override := `
[harnesses.codex]
steer = false

[harnesses.opencode]
steer = true
`
	if err := os.WriteFile(cfgPath, []byte(override), 0o644); err != nil {
		t.Fatal(err)
	}
	reg, err := LoadHarnessRegistry(cfgPath, fakeLookPath(map[string]string{}))
	if err != nil {
		t.Fatal(err)
	}
	if reg.SupportsSteer("codex") {
		t.Fatal("expected TOML steer=false to override codex default")
	}
	if !reg.SupportsSteer("opencode") {
		t.Fatal("expected TOML steer=true to enable opencode")
	}
}

func TestLoadHarnessRegistryIgnoresPermissionError(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("POSIX non-root permission test")
	}
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "harnesses.toml")
	if err := os.WriteFile(cfgPath, []byte("[harnesses.agy]\nreasoning_flag = \"--broken\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(cfgPath, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(cfgPath, 0o644)
	})

	reg, err := LoadHarnessRegistry(cfgPath, fakeLookPath(map[string]string{
		"agy": "/usr/local/bin/agy",
	}))
	if err != nil {
		t.Fatalf("expected unreadable harnesses.toml to fall back to built-ins, got %v", err)
	}
	argv, err := reg.BuildCommand("agy", "", "high", "full")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"agy", "--effort", "high", "--dangerously-skip-permissions"}
	if !reflect.DeepEqual(argv, want) {
		t.Fatalf("agy argv = %v, want %v", argv, want)
	}
}
