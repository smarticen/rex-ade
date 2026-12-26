package config

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestFreshAndResumedCommandsShareTemplateArguments(t *testing.T) {
	reg, err := registryFromText(t, `
[harnesses.tool]
bin = '/path with spaces/tool'
model_flag = '--model={model}'
reasoning_flag = '--effort {reasoning}'
context_flag = '--text {context_text}'
context_file_flag = '--file {context_file}'
session_id_flag = '--new {session_id}'
resume_flag = '--old {session_id}'
permission_readonly = '--mode "read only"'
extra_args = ["a,b", "two words", "{session_id}"]
cmd_template = '{bin} "new agent" {session_id_flag} {model_flag} {reasoning_flag} {permission_flag} {context_flag} {context_file_flag} {extra_args}'
resume_cmd_template = '{bin} "old agent" {resume_flag} {model_flag} {reasoning_flag} {permission_flag} {context_flag} {context_file_flag} {extra_args}'
`)
	if err != nil {
		t.Fatal(err)
	}
	opts := CommandOptions{
		Harness: "tool", Model: "x {reasoning}", Reasoning: "high", Permission: "readonly",
		ContextText: "line one\n{session_id} {context_toml} $HOME", ContextFile: "/path to/{context_text}.md",
		SessionID: "session path",
	}
	for _, stage := range []string{"new", "old"} {
		opts.Resume = stage == "old"
		argv, err := reg.BuildCommandWithOptions(opts)
		want := []string{
			"/path with spaces/tool", stage + " agent", "--" + stage, "session path",
			"--model=x {reasoning}", "--effort", "high", "--mode", "read only",
			"--text", opts.ContextText, "--file", opts.ContextFile, "a,b", "two words", "{session_id}",
		}
		if err != nil || !reflect.DeepEqual(argv, want) {
			t.Errorf("stage %s got %#v, want %#v (%v)", stage, argv, want, err)
		}
	}
}

func TestCodexInstructionsAreLiteralTOML(t *testing.T) {
	reg, err := registryFromText(t, "")
	if err != nil {
		t.Fatal(err)
	}
	context := "A\nB\t\"title\" <task> 👩🏽‍💻 \x01 \x7f {session_id} {context_toml}"
	argv, err := reg.BuildCommandWithOptions(CommandOptions{
		Harness: "codex", Permission: "native", SessionID: "sid", ContextText: context,
	})
	if err != nil {
		t.Fatal(err)
	}
	quoted := strings.TrimPrefix(argv[len(argv)-1], "developer_instructions=")
	var decoded string
	if err := json.Unmarshal([]byte(quoted), &decoded); err != nil || decoded != context || strings.ContainsRune(quoted, '\x7f') {
		t.Fatalf("invalid instructions %q, decoded %q (%v)", quoted, decoded, err)
	}
}

func TestPermissionValidationAndExplicitResumeOverride(t *testing.T) {
	reg, err := registryFromText(t, "[harnesses.codex]\npermission_auto = '--custom-auto'")
	if err != nil {
		t.Fatal(err)
	}
	for _, level := range []string{"auto", "native"} {
		got, err := reg.BuildCommandWithOptions(CommandOptions{
			Harness: "codex", Permission: level, Model: "default", SessionID: "sid", Resume: true,
		})
		want := []string{"codex", "resume", "-c", "model_reasoning_effort=high"}
		if level == "auto" {
			want = append(want, "--custom-auto")
		}
		want = append(want, "sid")
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s got %#v, want %#v (%v)", level, got, want, err)
		}
	}
	if _, err := reg.BuildCommand("codex", "", "", "unknown"); err == nil {
		t.Fatal("invalid permission silently discarded")
	}
	if _, err := reg.BuildCommand("claude", "", "", "collaborate"); err == nil {
		t.Fatal("accepted Codex-specific flags on another harness")
	}
}

func TestInvalidCommandTemplates(t *testing.T) {
	for _, template := range []string{
		`cmd_template = "{model} --launch"`,
		`cmd_template = "{bin} {misspelled_flag}"`,
		`cmd_template = "{bin} --label='broken"`,
		`cmd_template = "{bin} prefix={extra_args}"`,
		`resume_cmd_template = "{bin} --continue"`,
	} {
		reg, err := registryFromText(t, "[harnesses.tool]\n"+template)
		if err != nil {
			t.Fatal(err)
		}
		argv, err := reg.BuildCommandWithOptions(CommandOptions{
			Harness: "tool", Model: "other", SessionID: "sid", Resume: strings.HasPrefix(template, "resume"),
		})
		if err == nil || argv != nil {
			t.Errorf("unsafe or incomplete template accepted %q: %#v", template, argv)
		}
	}
}

func TestPermissionWithoutFlagsIsNotShownAsEnforced(t *testing.T) {
	reg, err := registryFromText(t, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"pi", "opencode", "dsh"} {
		if _, err := reg.BuildCommand(name, "default", "", "readonly"); err == nil || !strings.Contains(err.Error(), "permission_readonly") {
			t.Errorf("%s silently ignored readonly: %v", name, err)
		}
		if _, err := reg.BuildCommand(name, "default", "", "native"); err != nil {
			t.Error(err)
		}
	}
	pi, _ := reg.Resolve("pi")
	if got := pi.Permission("auto"); got != "native" {
		t.Fatalf("Pi mode %q", got)
	}
	reg, err = registryFromText(t, "[harnesses.codex]\ncmd_template = '{bin} {context_flag}'")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.BuildCommand("codex", "default", "", "readonly"); err == nil {
		t.Fatal("template discarded readonly")
	}
}

func TestSupportsContextTracksActualTemplate(t *testing.T) {
	for _, tc := range []struct {
		h    Harness
		want bool
	}{
		{Harness{ContextFlag: "--prompt {context_text}"}, true},
		{Harness{CmdTemplate: "{bin} {context_text}"}, true},
		{Harness{CmdTemplate: "{bin} {context_file_flag}"}, false},
		{Harness{CmdTemplate: "{bin} {context_file_flag}", ContextFileFlag: "--load {context_file}"}, true},
		{Harness{CmdTemplate: "{bin} -v", ContextFlag: "--prompt {context_text}"}, false},
	} {
		if tc.h.SupportsContext() != tc.want {
			t.Errorf("context: %+v", tc)
		}
	}
}
