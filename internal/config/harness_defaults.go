package config

import (
	"fmt"
	"strconv"
	"strings"
)

// BuiltinHarnesses returns an independent copy of the standard engines.
// The same definitions generate the human-editable doctor configuration.
func BuiltinHarnesses() map[string]Harness {
	registry := make(map[string]Harness)
	for _, h := range harnessDefaults() {
		registry[h.Name] = h
	}
	return registry
}

func harnessDefaults() []Harness {
	return []Harness{
		{
			Name:              "codex",
			DisplayName:       "OpenAI Codex CLI",
			Bin:               "codex",
			ModelFlag:         "-m {model}",
			ReasoningFlag:     "-c model_reasoning_effort={reasoning}",
			ContextFlag:       "-c developer_instructions={context_toml}",
			ResumeCmdTemplate: "{bin} resume {model_flag} {reasoning_flag} {permission_flag} {extra_args} {session_id}",
			Steer:             new(true),
			PermissionFlags: map[string]string{
				"readonly": "--sandbox read-only",
				"auto":     "--full-auto",
				"full":     "--dangerously-bypass-approvals-and-sandbox",
			},
			DefaultModel:  "gpt-5.3-codex",
			DefaultReason: "high",
			DefaultPerm:   "full",
			InstallHint:   "npm i -g @openai/codex",
		},
		{
			Name:            "claude",
			DisplayName:     "Claude Code",
			Bin:             "claude",
			Aliases:         []string{"claude-code", "claude_code"},
			ModelFlag:       "--model {model}",
			ReasoningFlag:   "--effort {reasoning}",
			ContextFileFlag: "--append-system-prompt-file {context_file}",
			SessionIDFlag:   "--session-id {session_id}",
			ResumeFlag:      "--resume {session_id}",
			Steer:           new(true),
			PermissionFlags: map[string]string{
				"readonly": "--permission-mode plan",
				"auto":     "--permission-mode acceptEdits",
				"full":     "--dangerously-skip-permissions",
			},
			DefaultModel:  "claude-sonnet-4-6",
			DefaultReason: "medium",
			DefaultPerm:   "full",
			InstallHint:   "npm i -g @anthropic-ai/claude-code",
		},
		{
			Name:          "agy",
			DisplayName:   "Antigravity CLI",
			Bin:           "agy",
			ModelFlag:     "--model {model}",
			ReasoningFlag: "--effort {reasoning}",
			ResumeFlag:    "--resume {session_id}",
			Steer:         new(false),
			PermissionFlags: map[string]string{
				"readonly": "--mode plan",
				"auto":     "--mode auto",
				"full":     "--dangerously-skip-permissions",
			},
			DefaultModel:  "default",
			DefaultReason: "medium",
			DefaultPerm:   "full",
			InstallHint:   "Install Google Antigravity CLI (agy) and ensure it is on PATH",
		},
		{
			Name:          "dsh",
			DisplayName:   "DeepSeek Harness",
			Bin:           "dsh",
			ModelFlag:     "--model {model}",
			ReasoningFlag: "--reasoning {reasoning}",
			Steer:         new(false),
			PermissionFlags: map[string]string{
				"readonly": "",
				"auto":     "",
				"full":     "",
			},
			DefaultModel:  "deepseek-reasoner",
			DefaultReason: "high",
			DefaultPerm:   "auto",
			InstallHint:   "Install DeepSeek Harness (dsh) and ensure it is on PATH",
		},
		{
			Name:          "opencode",
			DisplayName:   "OpenCode",
			Bin:           "opencode",
			ModelFlag:     "--model {model}",
			ReasoningFlag: "--reasoning {reasoning}",
			ResumeFlag:    "-s {session_id}",
			Steer:         new(false),
			PermissionFlags: map[string]string{
				"readonly": "",
				"auto":     "--auto",
				"full":     "--auto",
			},
			DefaultModel:  "default",
			DefaultReason: "medium",
			DefaultPerm:   "full",
			InstallHint:   "brew install anomalyco/tap/opencode",
		},
		{
			Name:          "pi",
			DisplayName:   "Pi Coding Agent",
			Bin:           "pi",
			ModelFlag:     "--model {model}",
			ReasoningFlag: "--thinking {reasoning}",
			ContextFlag:   "--append-system-prompt {context_text}",
			SessionIDFlag: "--session {session_id}",
			ResumeFlag:    "--session {session_id}",
			Steer:         new(true),
			PermissionFlags: map[string]string{
				"readonly": "",
				"auto":     "",
				"full":     "",
			},
			DefaultModel:  "default",
			DefaultReason: "medium",
			DefaultPerm:   "auto",
			InstallHint:   "npm i -g @mariozechner/pi-coding-agent",
		},
	}
}

// DefaultHarnessesTOML renders the same command defaults used without a file.
func DefaultHarnessesTOML() string {
	var b strings.Builder
	b.WriteString(`# rex-ade supported agent harness whitelist (human-maintained only).
# team.md may only reference harness names registered here, and rex-ade will
# verify that each binary is actually installed on PATH before launching.
#
# Team permissions
#   native       Use the CLI's own settings.
#   readonly     Require an explicit read-only or plan flag.
#   auto, full   Use the configured flag. Empty flags keep native behavior.
#   collaborate  Standard Codex only. Allows workspace, network and ADE state access.
# Omitting permission in team.md retains the legacy full default. The built-in
# full flags for Codex, Claude and agy bypass normal approval prompts.
`)
	field := func(name, value string) {
		if value != "" {
			fmt.Fprintf(&b, "%s = %q\n", name, value)
		}
	}
	array := func(name string, values []string) {
		quoted := make([]string, len(values))
		for i, v := range values {
			quoted[i] = strconv.Quote(v)
		}
		fmt.Fprintf(&b, "%s = [%s]\n", name, strings.Join(quoted, ", "))
	}
	for _, h := range harnessDefaults() {
		fmt.Fprintf(&b, "\n[harnesses.%s]\n", h.Name)
		field("display_name", h.DisplayName)
		field("bin", h.Bin)
		if len(h.Aliases) > 0 {
			array("aliases", h.Aliases)
		}
		field("model_flag", h.ModelFlag)
		field("reasoning_flag", h.ReasoningFlag)
		field("context_flag", h.ContextFlag)
		field("context_file_flag", h.ContextFileFlag)
		field("session_id_flag", h.SessionIDFlag)
		field("resume_flag", h.ResumeFlag)
		field("cmd_template", h.CmdTemplate)
		field("resume_cmd_template", h.ResumeCmdTemplate)
		fmt.Fprintf(&b, "steer = %t\n", h.SupportsSteer())
		for _, level := range []string{"readonly", "auto", "full"} {
			fmt.Fprintf(&b, "permission_%s = %q\n", level, h.PermissionFlags[level])
		}
		field("default_model", h.DefaultModel)
		field("default_reasoning", h.DefaultReason)
		field("default_permission", h.DefaultPerm)
		array("extra_args", h.ExtraArgs)
	}
	return b.String()
}
