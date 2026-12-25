package config

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
)

// Harness defines a whitelisted CLI agent engine that rex-ade is allowed to launch.
// harnesses.toml is maintained by the human user only; team.md may only reference names registered here.
type Harness struct {
	Name              string
	DisplayName       string
	Bin               string
	Aliases           []string
	ModelFlag         string
	ReasoningFlag     string
	ContextFlag       string            // e.g. `-c developer_instructions={context_toml}` or `--append-system-prompt {context_text}`
	ContextFileFlag   string            // e.g. `--append-system-prompt-file {context_file}`
	SessionIDFlag     string            // e.g. `--session-id {session_id}` or `--session {session_id}`
	ResumeFlag        string            // e.g. `--resume {session_id}` or `-s {session_id}`
	ResumeCmdTemplate string            // e.g. `{bin} resume {model_flag} {reasoning_flag} {permission_flag} {extra_args} {session_id}`
	Steer             *bool             // whether mid-turn input injection while working is supported
	PermissionFlags   map[string]string // keys: "readonly", "auto", "full"
	ExtraArgs         []string
	CmdTemplate       string
	DefaultModel      string
	DefaultReason     string
	DefaultPerm       string // "readonly" | "auto" | "full"
	InstallHint       string
}

// HarnessStatus combines a harness definition with local installation detection.
type HarnessStatus struct {
	Harness   Harness
	Installed bool
	BinPath   string
}

// LookPathFunc abstracts exec.LookPath for deterministic testing.
type LookPathFunc func(file string) (string, error)

func boolPtr(v bool) *bool { return &v }

// SupportsSteer reports whether this harness accepts mid-turn input while working.
func (h Harness) SupportsSteer() bool {
	return h.Steer != nil && *h.Steer
}

// BuiltinHarnesses returns the 6 supported agent engines out of the box:
// codex, claude (Claude Code), agy, dsh, opencode, and pi.
func BuiltinHarnesses() map[string]Harness {
	return map[string]Harness{
		"codex": {
			Name:              "codex",
			DisplayName:       "OpenAI Codex CLI",
			Bin:               "codex",
			ModelFlag:         "-m {model}",
			ReasoningFlag:     "-c model_reasoning_effort={reasoning}",
			ContextFlag:       "-c developer_instructions={context_toml}",
			ResumeCmdTemplate: "{bin} resume {model_flag} {reasoning_flag} {permission_flag} {extra_args} {session_id}",
			Steer:             boolPtr(true),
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
		"claude": {
			Name:            "claude",
			DisplayName:     "Claude Code",
			Bin:             "claude",
			Aliases:         []string{"claude-code", "claude_code"},
			ModelFlag:       "--model {model}",
			ReasoningFlag:   "--effort {reasoning}",
			ContextFileFlag: "--append-system-prompt-file {context_file}",
			SessionIDFlag:   "--session-id {session_id}",
			ResumeFlag:      "--resume {session_id}",
			Steer:           boolPtr(true),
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
		"agy": {
			Name:          "agy",
			DisplayName:   "Antigravity CLI",
			Bin:           "agy",
			ModelFlag:     "--model {model}",
			ReasoningFlag: "--effort {reasoning}",
			ResumeFlag:    "--resume {session_id}",
			Steer:         boolPtr(false),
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
		"dsh": {
			Name:          "dsh",
			DisplayName:   "DeepSeek Harness",
			Bin:           "dsh",
			ModelFlag:     "--model {model}",
			ReasoningFlag: "--reasoning {reasoning}",
			Steer:         boolPtr(false),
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
		"opencode": {
			Name:          "opencode",
			DisplayName:   "OpenCode",
			Bin:           "opencode",
			ModelFlag:     "--model {model}",
			ReasoningFlag: "--reasoning {reasoning}",
			ResumeFlag:    "-s {session_id}",
			Steer:         boolPtr(false),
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
		"pi": {
			Name:          "pi",
			DisplayName:   "Pi Coding Agent",
			Bin:           "pi",
			ModelFlag:     "--model {model}",
			ReasoningFlag: "--thinking {reasoning}",
			ContextFlag:   "--append-system-prompt {context_text}",
			SessionIDFlag: "--session {session_id}",
			ResumeFlag:    "--session {session_id}",
			Steer:         boolPtr(true),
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

// HarnessRegistry stores whitelisted harnesses and resolves aliases & local availability.
type HarnessRegistry struct {
	harnesses map[string]Harness
	aliases   map[string]string
	lookPath  LookPathFunc
}

// LoadHarnessRegistry loads built-in harnesses and merges overrides from harnesses.toml if present.
func LoadHarnessRegistry(cfgPath string, lookPath LookPathFunc) (*HarnessRegistry, error) {
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	reg := &HarnessRegistry{
		harnesses: BuiltinHarnesses(),
		aliases:   map[string]string{},
		lookPath:  lookPath,
	}
	if cfgPath != "" {
		if data, err := os.ReadFile(cfgPath); err == nil {
			overrides, err := ParseHarnessesTOML(string(data))
			if err != nil {
				return nil, fmt.Errorf("parse %s: %w", cfgPath, err)
			}
			for name, h := range overrides {
				if existing, ok := reg.harnesses[name]; ok {
					h = mergeHarness(existing, h)
				}
				h.Name = name
				if h.Bin == "" {
					h.Bin = name
				}
				if h.DisplayName == "" {
					h.DisplayName = name
				}
				reg.harnesses[name] = h
			}
		} else if !os.IsNotExist(err) && !os.IsPermission(err) {
			return nil, err
		}
	}
	for name, h := range reg.harnesses {
		reg.aliases[strings.ToLower(name)] = name
		for _, a := range h.Aliases {
			reg.aliases[strings.ToLower(strings.TrimSpace(a))] = name
		}
	}
	return reg, nil
}

func mergeHarness(base, over Harness) Harness {
	if over.DisplayName != "" {
		base.DisplayName = over.DisplayName
	}
	if over.Bin != "" {
		base.Bin = over.Bin
	}
	if len(over.Aliases) > 0 {
		base.Aliases = over.Aliases
	}
	if over.ModelFlag != "" {
		base.ModelFlag = over.ModelFlag
	}
	if over.ReasoningFlag != "" {
		base.ReasoningFlag = over.ReasoningFlag
	}
	if over.ContextFlag != "" {
		base.ContextFlag = over.ContextFlag
	}
	if over.ContextFileFlag != "" {
		base.ContextFileFlag = over.ContextFileFlag
	}
	if over.SessionIDFlag != "" {
		base.SessionIDFlag = over.SessionIDFlag
	}
	if over.ResumeFlag != "" {
		base.ResumeFlag = over.ResumeFlag
	}
	if over.ResumeCmdTemplate != "" {
		base.ResumeCmdTemplate = over.ResumeCmdTemplate
	}
	if over.Steer != nil {
		base.Steer = boolPtr(*over.Steer)
	}
	if len(over.PermissionFlags) > 0 {
		if base.PermissionFlags == nil {
			base.PermissionFlags = map[string]string{}
		}
		for k, v := range over.PermissionFlags {
			base.PermissionFlags[k] = v
		}
	}
	if len(over.ExtraArgs) > 0 {
		base.ExtraArgs = over.ExtraArgs
	}
	if over.CmdTemplate != "" {
		base.CmdTemplate = over.CmdTemplate
	}
	if over.DefaultModel != "" {
		base.DefaultModel = over.DefaultModel
	}
	if over.DefaultReason != "" {
		base.DefaultReason = over.DefaultReason
	}
	if over.DefaultPerm != "" {
		base.DefaultPerm = over.DefaultPerm
	}
	if over.InstallHint != "" {
		base.InstallHint = over.InstallHint
	}
	return base
}

// Resolve returns the canonical Harness for a name or alias (e.g. "claude-code" -> "claude").
func (r *HarnessRegistry) Resolve(name string) (Harness, bool) {
	canon, ok := r.aliases[strings.ToLower(strings.TrimSpace(name))]
	if !ok {
		return Harness{}, false
	}
	h, ok := r.harnesses[canon]
	return h, ok
}

// SupportsSteer reports whether the named harness supports mid-turn steer delivery while working.
func (r *HarnessRegistry) SupportsSteer(name string) bool {
	if r == nil || name == "" {
		return false
	}
	h, ok := r.Resolve(name)
	return ok && h.SupportsSteer()
}

// CheckInstalled checks whether the named harness is both whitelisted and present on PATH.
func (r *HarnessRegistry) CheckInstalled(name string) (HarnessStatus, error) {
	h, ok := r.Resolve(name)
	if !ok {
		return HarnessStatus{}, fmt.Errorf("harness %q is not registered in harnesses.toml whitelist", name)
	}
	binPath, err := r.lookPath(h.Bin)
	if err != nil {
		return HarnessStatus{Harness: h, Installed: false}, nil
	}
	return HarnessStatus{Harness: h, Installed: true, BinPath: binPath}, nil
}

// DetectAll returns the installation status of all registered harnesses in deterministic order.
func (r *HarnessRegistry) DetectAll() []HarnessStatus {
	names := make([]string, 0, len(r.harnesses))
	for name := range r.harnesses {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]HarnessStatus, 0, len(names))
	for _, name := range names {
		st, _ := r.CheckInstalled(name)
		out = append(out, st)
	}
	return out
}

// InstalledNames returns the sorted names of harnesses that are actually installed locally.
func (r *HarnessRegistry) InstalledNames() []string {
	var out []string
	for _, st := range r.DetectAll() {
		if st.Installed {
			out = append(out, st.Harness.Name)
		}
	}
	return out
}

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

// BuildCommandWithOptions compiles a harness command for either a new or resumed session.
func (r *HarnessRegistry) BuildCommandWithOptions(opts CommandOptions) ([]string, error) {
	st, err := r.CheckInstalled(opts.Harness)
	if err != nil {
		return nil, err
	}
	if !st.Installed {
		hint := ""
		if st.Harness.InstallHint != "" {
			hint = fmt.Sprintf(" (install: %s)", st.Harness.InstallHint)
		}
		return nil, fmt.Errorf("harness %q (binary %q) is not installed locally%s", st.Harness.Name, st.Harness.Bin, hint)
	}
	h := st.Harness
	model := opts.Model
	if model == "" {
		model = h.DefaultModel
	}
	reasoning := opts.Reasoning
	if reasoning == "" {
		reasoning = h.DefaultReason
	}
	permission := opts.Permission
	if permission == "" {
		permission = h.DefaultPerm
	}
	if permission == "collaborate" && (h.Name != "codex" || h.CmdTemplate != "") {
		return nil, fmt.Errorf("collaborate requires the standard Codex command")
	}
	permFlag := ""
	if permission != "" && h.PermissionFlags != nil {
		permFlag = h.PermissionFlags[strings.ToLower(permission)]
	}
	if permission == "collaborate" {
		permFlag = "--ask-for-approval never --sandbox workspace-write -c sandbox_workspace_write.network_access=true"
	} else if opts.Resume && h.Name == "codex" && strings.EqualFold(permission, "auto") {
		// codex resume does not support --full-auto; map to equivalent supported flags.
		permFlag = "--sandbox workspace-write --ask-for-approval on-request"
	}

	expandFlag := func(flagTpl string) []string {
		if flagTpl == "" {
			return nil
		}
		var out []string
		for _, tok := range strings.Fields(flagTpl) {
			out = append(out, expandTokenWithSession(tok, h.Bin, model, reasoning, opts.ContextText, opts.ContextFile, opts.SessionID))
		}
		return out
	}

	modelArgs := []string(nil)
	if model != "" && model != "default" && h.ModelFlag != "" {
		modelArgs = expandFlag(h.ModelFlag)
	}
	reasoningArgs := []string(nil)
	if reasoning != "" && h.ReasoningFlag != "" {
		reasoningArgs = expandFlag(h.ReasoningFlag)
	}
	permArgs := []string(nil)
	if permFlag != "" {
		permArgs = strings.Fields(permFlag)
	}
	ctxArgs := []string(nil)
	if opts.ContextFile != "" && h.ContextFileFlag != "" {
		ctxArgs = expandFlag(h.ContextFileFlag)
	} else if opts.ContextText != "" && h.ContextFlag != "" {
		ctxArgs = expandFlag(h.ContextFlag)
	}
	sessionIDArgs := []string(nil)
	if !opts.Resume && opts.SessionID != "" && h.SessionIDFlag != "" {
		sessionIDArgs = expandFlag(h.SessionIDFlag)
	}

	if opts.Resume {
		if opts.SessionID == "" {
			return nil, fmt.Errorf("session ID is required to resume harness %q", h.Name)
		}
		if h.ResumeCmdTemplate != "" {
			tokens := strings.Fields(h.ResumeCmdTemplate)
			var argv []string
			for _, tok := range tokens {
				switch tok {
				case "{model_flag}":
					argv = append(argv, modelArgs...)
				case "{reasoning_flag}":
					argv = append(argv, reasoningArgs...)
				case "{permission_flag}":
					argv = append(argv, permArgs...)
				case "{context_flag}":
					if opts.ContextText != "" {
						argv = append(argv, expandFlag(h.ContextFlag)...)
					}
				case "{context_file_flag}":
					if opts.ContextFile != "" {
						argv = append(argv, expandFlag(h.ContextFileFlag)...)
					}
				case "{extra_args}":
					argv = append(argv, h.ExtraArgs...)
				default:
					argv = append(argv, expandTokenWithSession(tok, h.Bin, model, reasoning, opts.ContextText, opts.ContextFile, opts.SessionID))
				}
			}
			return argv, nil
		}
		if h.ResumeFlag == "" {
			return nil, fmt.Errorf("harness %q does not define a resume command", h.Name)
		}
		argv := []string{h.Bin}
		argv = append(argv, expandFlag(h.ResumeFlag)...)
		argv = append(argv, modelArgs...)
		argv = append(argv, reasoningArgs...)
		argv = append(argv, permArgs...)
		argv = append(argv, h.ExtraArgs...)
		return argv, nil
	}

	if h.CmdTemplate != "" {
		tokens := strings.Fields(h.CmdTemplate)
		var argv []string
		for _, tok := range tokens {
			switch tok {
			case "{extra_args}":
				argv = append(argv, h.ExtraArgs...)
			case "{permission_flag}":
				argv = append(argv, permArgs...)
			case "{session_id_flag}":
				argv = append(argv, sessionIDArgs...)
			default:
				argv = append(argv, expandTokenWithSession(tok, h.Bin, model, reasoning, opts.ContextText, opts.ContextFile, opts.SessionID))
			}
		}
		return argv, nil
	}

	argv := []string{h.Bin}
	argv = append(argv, modelArgs...)
	argv = append(argv, reasoningArgs...)
	argv = append(argv, permArgs...)
	argv = append(argv, ctxArgs...)
	argv = append(argv, sessionIDArgs...)
	argv = append(argv, h.ExtraArgs...)
	return argv, nil
}

func expandTokenWithSession(tok, bin, model, reasoning, contextText, contextFile, sessionID string) string {
	tok = strings.ReplaceAll(tok, "{bin}", bin)
	tok = strings.ReplaceAll(tok, "{model}", model)
	tok = strings.ReplaceAll(tok, "{reasoning}", reasoning)
	tok = strings.ReplaceAll(tok, "{context_file}", contextFile)
	tok = strings.ReplaceAll(tok, "{context_text}", contextText)
	tok = strings.ReplaceAll(tok, "{context_toml}", strconv.Quote(contextText))
	tok = strings.ReplaceAll(tok, "{session_id}", sessionID)
	return tok
}

// ParseHarnessesTOML parses the subset of TOML used by harnesses.toml:
// [harnesses.<name>] sections with string and string-array key-value pairs.
func ParseHarnessesTOML(content string) (map[string]Harness, error) {
	result := map[string]Harness{}
	var currentName string
	scanner := bufio.NewScanner(strings.NewReader(content))
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(stripTOMLComment(scanner.Text()))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			sec := strings.TrimSpace(line[1 : len(line)-1])
			if !strings.HasPrefix(sec, "harnesses.") {
				currentName = ""
				continue
			}
			currentName = strings.TrimSpace(strings.TrimPrefix(sec, "harnesses."))
			if currentName == "" {
				return nil, fmt.Errorf("line %d: empty harness section name", lineNo)
			}
			if _, ok := result[currentName]; !ok {
				result[currentName] = Harness{Name: currentName}
			}
			continue
		}
		if currentName == "" {
			continue
		}
		idx := strings.IndexByte(line, '=')
		if idx < 0 {
			return nil, fmt.Errorf("line %d: expected key = value", lineNo)
		}
		key := strings.TrimSpace(line[:idx])
		val := strings.TrimSpace(line[idx+1:])
		h := result[currentName]
		switch key {
		case "display_name":
			h.DisplayName = unquoteTOML(val)
		case "bin":
			h.Bin = unquoteTOML(val)
		case "aliases":
			h.Aliases = parseTOMLArray(val)
		case "model_flag":
			h.ModelFlag = unquoteTOML(val)
		case "reasoning_flag":
			h.ReasoningFlag = unquoteTOML(val)
		case "context_flag":
			h.ContextFlag = unquoteTOML(val)
		case "context_file_flag":
			h.ContextFileFlag = unquoteTOML(val)
		case "session_id_flag":
			h.SessionIDFlag = unquoteTOML(val)
		case "resume_flag":
			h.ResumeFlag = unquoteTOML(val)
		case "resume_cmd_template":
			h.ResumeCmdTemplate = unquoteTOML(val)
		case "steer":
			b, err := strconv.ParseBool(unquoteTOML(val))
			if err != nil {
				return nil, fmt.Errorf("line %d: invalid bool for steer: %q", lineNo, val)
			}
			h.Steer = boolPtr(b)
		case "permission_readonly", "permission_auto", "permission_full":
			if h.PermissionFlags == nil {
				h.PermissionFlags = map[string]string{}
			}
			level := strings.TrimPrefix(key, "permission_")
			h.PermissionFlags[level] = unquoteTOML(val)
		case "extra_args":
			h.ExtraArgs = parseTOMLArray(val)
		case "cmd_template":
			h.CmdTemplate = unquoteTOML(val)
		case "default_model":
			h.DefaultModel = unquoteTOML(val)
		case "default_reasoning":
			h.DefaultReason = unquoteTOML(val)
		case "default_permission":
			h.DefaultPerm = unquoteTOML(val)
		case "install_hint":
			h.InstallHint = unquoteTOML(val)
		}
		result[currentName] = h
	}
	return result, scanner.Err()
}

func stripTOMLComment(line string) string {
	inQuotes := false
	var quote byte
	for i := 0; i < len(line); i++ {
		c := line[i]
		if inQuotes {
			if c == '\\' && i+1 < len(line) {
				i++
				continue
			}
			if c == quote {
				inQuotes = false
			}
			continue
		}
		if c == '"' || c == '\'' {
			inQuotes = true
			quote = c
			continue
		}
		if c == '#' {
			return line[:i]
		}
	}
	return line
}

func unquoteTOML(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		return s[1 : len(s)-1]
	}
	return s
}

func parseTOMLArray(s string) []string {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "[") || !strings.HasSuffix(s, "]") {
		return nil
	}
	inner := strings.TrimSpace(s[1 : len(s)-1])
	if inner == "" {
		return nil
	}
	parts := strings.Split(inner, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if v := unquoteTOML(p); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// DefaultHarnessesTOML renders a reference harnesses.toml containing all 6 supported agents.
func DefaultHarnessesTOML() string {
	return `# rex-ade supported agent harness whitelist (human-maintained only).
# team.md may only reference harness names registered here, and rex-ade will
# verify that each binary is actually installed on PATH before launching.
#
# Permission levels (to avoid repetitive approval prompts):
#   readonly -> read-only / plan-only
#   auto     -> autonomous workspace edits with minimal prompts
#   full     -> full unrestricted / bypass approvals (default for codex & claude)

[harnesses.codex]
display_name = "OpenAI Codex CLI"
bin = "codex"
model_flag = "-m {model}"
reasoning_flag = "-c model_reasoning_effort={reasoning}"
context_flag = "-c developer_instructions={context_toml}"
resume_cmd_template = "{bin} resume {model_flag} {reasoning_flag} {permission_flag} {extra_args} {session_id}"
steer = true
permission_readonly = "--sandbox read-only"
permission_auto = "--full-auto"
permission_full = "--dangerously-bypass-approvals-and-sandbox"
default_model = "gpt-5.3-codex"
default_reasoning = "high"
default_permission = "full"
extra_args = []

[harnesses.claude]
display_name = "Claude Code"
bin = "claude"
aliases = ["claude-code", "claude_code"]
model_flag = "--model {model}"
reasoning_flag = "--effort {reasoning}"
context_file_flag = "--append-system-prompt-file {context_file}"
session_id_flag = "--session-id {session_id}"
resume_flag = "--resume {session_id}"
steer = true
permission_readonly = "--permission-mode plan"
permission_auto = "--permission-mode acceptEdits"
permission_full = "--dangerously-skip-permissions"
default_model = "claude-sonnet-4-6"
default_reasoning = "medium"
default_permission = "full"
extra_args = []

[harnesses.agy]
display_name = "Antigravity CLI"
bin = "agy"
model_flag = "--model {model}"
reasoning_flag = "--effort {reasoning}"
resume_flag = "--resume {session_id}"
steer = false
permission_readonly = "--mode plan"
permission_auto = "--mode auto"
permission_full = "--dangerously-skip-permissions"
default_model = "default"
default_reasoning = "medium"
default_permission = "full"
extra_args = []

[harnesses.dsh]
display_name = "DeepSeek Harness"
bin = "dsh"
model_flag = "--model {model}"
reasoning_flag = "--reasoning {reasoning}"
steer = false
permission_readonly = ""
permission_auto = ""
permission_full = ""
default_model = "deepseek-reasoner"
default_reasoning = "high"
default_permission = "auto"
extra_args = []

[harnesses.opencode]
display_name = "OpenCode"
bin = "opencode"
model_flag = "--model {model}"
reasoning_flag = "--reasoning {reasoning}"
resume_flag = "-s {session_id}"
steer = false
permission_readonly = ""
permission_auto = "--auto"
permission_full = "--auto"
default_model = "default"
default_reasoning = "medium"
default_permission = "full"
extra_args = []

[harnesses.pi]
display_name = "Pi Coding Agent"
bin = "pi"
model_flag = "--model {model}"
reasoning_flag = "--thinking {reasoning}"
context_flag = "--append-system-prompt {context_text}"
session_id_flag = "--session {session_id}"
resume_flag = "--session {session_id}"
steer = true
permission_readonly = ""
permission_auto = ""
permission_full = ""
default_model = "default"
default_reasoning = "medium"
default_permission = "auto"
extra_args = []
`
}
