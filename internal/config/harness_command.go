package config

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// CommandOptions controls how a harness command is compiled, including optional startup context
// and session creation/resume flags.
type CommandOptions struct {
	Harness     string
	Model       string
	Reasoning   string
	Permission  string
	ContextText string
	ContextFile string
	SessionID   string
	Resume      bool
}

// BuildCommand compiles a harness + model + reasoning + permission into an argv slice without startup context.
func (r *HarnessRegistry) BuildCommand(harnessName, model, reasoning, permission string) ([]string, error) {
	return r.BuildCommandWithOptions(CommandOptions{
		Harness:    harnessName,
		Model:      model,
		Reasoning:  reasoning,
		Permission: permission,
	})
}

// BuildCommandWithContext compiles a harness + model + reasoning + permission + optional silent startup context
// into an argv slice. Context values are substituted per-token so spaces are preserved intact.
func (r *HarnessRegistry) BuildCommandWithContext(harnessName, model, reasoning, permission, contextText, contextFile string) ([]string, error) {
	return r.BuildCommandWithOptions(CommandOptions{
		Harness:     harnessName,
		Model:       model,
		Reasoning:   reasoning,
		Permission:  permission,
		ContextText: contextText,
		ContextFile: contextFile,
	})
}

const (
	newCommand    = "{bin} {model_flag} {reasoning_flag} {permission_flag} {context_file_flag} {context_flag} {session_id_flag} {extra_args}"
	resumeCommand = "{bin} {resume_flag} {model_flag} {reasoning_flag} {permission_flag} {extra_args}"
)

func validPermission(level string) bool {
	switch level {
	case "", "native", "readonly", "auto", "full", "collaborate":
		return true
	}
	return false
}

// Permission returns the mode actually requested from the CLI. An empty
// flag for an unrestricted/default mode leaves the CLI in its native mode.
func (h Harness) Permission(level string) string {
	level = strings.ToLower(strings.TrimSpace(level))
	if level == "" {
		level = h.DefaultPerm
	}
	if level == "" || (level == "auto" || level == "full") && strings.TrimSpace(h.PermissionFlags[level]) == "" {
		return "native"
	}
	return level
}

func (h Harness) permissionFlag(level string, resume bool) (string, error) {
	level = h.Permission(level)
	if !validPermission(level) {
		return "", fmt.Errorf("unknown permission %q", level)
	}
	if level == "collaborate" {
		if h.Name != "codex" || h.CmdTemplate != "" {
			return "", fmt.Errorf("collaborate requires the standard Codex command")
		}
		return "--ask-for-approval never --sandbox workspace-write -c sandbox_workspace_write.network_access=true", nil
	}
	flag := h.PermissionFlags[level]
	if level == "readonly" && strings.TrimSpace(flag) == "" {
		return "", fmt.Errorf("harness %q has no permission_readonly flag", h.Name)
	}
	if resume && h.Name == "codex" && level == "auto" && flag == "--full-auto" {
		// Preserve explicit overrides. Only the standard --full-auto switch
		// needs translating for the Codex resume subcommand.
		return "--sandbox workspace-write --ask-for-approval on-request", nil
	}
	return flag, nil
}

// BuildCommandWithOptions compiles fresh and resumed sessions through the
// same argv expansion path. No command is interpreted by a shell.
func (r *HarnessRegistry) BuildCommandWithOptions(opts CommandOptions) ([]string, error) {
	st, err := r.CheckInstalled(opts.Harness)
	if err != nil {
		return nil, err
	}
	h := st.Harness
	if !st.Installed {
		hint := ""
		if h.InstallHint != "" {
			hint = fmt.Sprintf(" (install: %s)", h.InstallHint)
		}
		return nil, fmt.Errorf("harness %q (binary %q) is not installed locally%s", h.Name, h.Bin, hint)
	}
	if opts.Model == "" {
		opts.Model = h.DefaultModel
	}
	if opts.Reasoning == "" {
		opts.Reasoning = h.DefaultReason
	}
	opts.Permission = h.Permission(opts.Permission)
	permission, err := h.permissionFlag(opts.Permission, opts.Resume)
	if err != nil {
		return nil, err
	}

	template := h.CmdTemplate
	if opts.Resume {
		if strings.TrimSpace(opts.SessionID) == "" {
			return nil, fmt.Errorf("session ID is required to resume harness %q", h.Name)
		}
		template = h.ResumeCmdTemplate
		if template == "" {
			if h.ResumeFlag == "" {
				return nil, fmt.Errorf("harness %q does not define a resume command", h.Name)
			}
			template = resumeCommand
		}
	} else if template == "" {
		template = newCommand
		if opts.ContextFile != "" && h.ContextFileFlag != "" {
			h.ContextFlag = ""
		}
	}

	when := func(enabled bool, value string) string {
		if enabled {
			return value
		}
		return ""
	}
	argv, err := expandCommand(template, h, opts, map[string]string{
		"{model_flag}":        when(opts.Model != "" && opts.Model != "default", h.ModelFlag),
		"{reasoning_flag}":    when(opts.Reasoning != "", h.ReasoningFlag),
		"{permission_flag}":   permission,
		"{context_flag}":      when(opts.ContextText != "", h.ContextFlag),
		"{context_file_flag}": when(opts.ContextFile != "", h.ContextFileFlag),
		"{session_id_flag}":   when(!opts.Resume && opts.SessionID != "", h.SessionIDFlag),
		"{resume_flag}":       when(opts.Resume, h.ResumeFlag),
	})
	if err != nil {
		return nil, fmt.Errorf("harness %q: %w", h.Name, err)
	}
	return argv, nil
}

var placeholder = regexp.MustCompile(`\{[a-zA-Z_][a-zA-Z0-9_]*\}`)

// JSON string escapes are also valid in TOML basic strings. Go's %q would
// use \xNN for some controls, which a TOML reader cannot decode.
func quoteContext(text string) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(text)
	return strings.ReplaceAll(strings.TrimSuffix(b.String(), "\n"), "\x7f", "\\u007f")
}

// Parse templates before expanding values. An inserted path or instruction
// stays one argument and its braces cannot trigger further substitutions.
func expandCommand(template string, h Harness, opts CommandOptions, flags map[string]string) ([]string, error) {
	words, err := templateWords(template)
	if err != nil {
		return nil, err
	}
	if len(words) == 0 || strings.TrimSpace(words[0]) == "" || placeholder.MatchString(strings.ReplaceAll(words[0], "{bin}", "")) {
		return nil, fmt.Errorf("command requires a fixed executable or {bin}")
	}
	var argv []string
	var usedSession, usedPermission bool
	expand := func(key string) string {
		switch key {
		case "{bin}":
			return h.Bin
		case "{model}":
			return opts.Model
		case "{reasoning}":
			return opts.Reasoning
		case "{context_text}":
			return opts.ContextText
		case "{context_file}":
			return opts.ContextFile
		case "{context_toml}":
			return quoteContext(opts.ContextText)
		case "{session_id}":
			usedSession = true
			return opts.SessionID
		default:
			err = fmt.Errorf("invalid argument placeholder %s", key)
			return ""
		}
	}
	for _, word := range words {
		if word == "{extra_args}" {
			argv = append(argv, h.ExtraArgs...)
			continue
		}
		parts := []string{word}
		if flag, ok := flags[word]; ok {
			if word == "{permission_flag}" && strings.TrimSpace(flag) != "" {
				usedPermission = true
			}
			parts, err = templateWords(flag)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", word, err)
			}
		}
		for _, part := range parts {
			arg := placeholder.ReplaceAllStringFunc(part, expand)
			if err != nil {
				return nil, err
			}
			if strings.ContainsRune(arg, 0) {
				return nil, fmt.Errorf("NUL byte in command argument")
			}
			argv = append(argv, arg)
		}
	}
	if (opts.Permission == "readonly" || opts.Permission == "collaborate") && !usedPermission {
		return nil, fmt.Errorf("permission %s requires {permission_flag} in the command template", opts.Permission)
	}
	if opts.Resume && !usedSession {
		return nil, fmt.Errorf("resume command must include {session_id}")
	}
	return argv, nil
}

// templateWords only groups quoted arguments. It does not evaluate variables,
// commands or globs, and leaves backslashes in file paths intact.
func templateWords(s string) ([]string, error) {
	var words []string
	var word strings.Builder
	var quote byte
	started := false
	flush := func() {
		if started {
			words = append(words, word.String())
			word.Reset()
			started = false
		}
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\' && quote != '\'' && i+1 < len(s) && strings.ContainsRune(" \"'", rune(s[i+1])):
			i++
			word.WriteByte(s[i])
		case quote != 0:
			if c == quote {
				quote = 0
			} else {
				word.WriteByte(c)
			}
		case c == '\'' || c == '"':
			quote = c
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			flush()
			continue
		default:
			word.WriteByte(c)
		}
		started = true
	}
	if quote != 0 {
		return nil, fmt.Errorf("unterminated quote in argument template")
	}
	flush()
	return words, nil
}
