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
	Name            string
	DisplayName     string
	Bin             string
	Aliases         []string
	ModelFlag       string
	ReasoningFlag   string
	ContextFlag     string            // e.g. `-c developer_instructions={context_toml}` or `--append-system-prompt {context_text}`
	ContextFileFlag string            // e.g. `--append-system-prompt-file {context_file}`
	PermissionFlags map[string]string // keys: "readonly", "auto", "full"
	ExtraArgs       []string
	CmdTemplate     string
	DefaultModel    string
	DefaultReason   string
	DefaultPerm     string // "readonly" | "auto" | "full"
	InstallHint     string
}

// HarnessStatus combines a harness definition with local installation detection.
type HarnessStatus struct {
	Harness   Harness
	Installed bool
	BinPath   string
}

// LookPathFunc abstracts exec.LookPath for deterministic testing.
type LookPathFunc func(file string) (string, error)

// BuiltinHarnesses returns the 6 supported agent engines out of the box:
// codex, claude (Claude Code), agy, dsh, opencode, and pi.
func BuiltinHarnesses() map[string]Harness {
	return map[string]Harness{
		"codex": {
			Name:          "codex",
			DisplayName:   "OpenAI Codex CLI",
			Bin:           "codex",
			ModelFlag:     "-m {model}",
			ReasoningFlag: "-c model_reasoning_effort={reasoning}",
			ContextFlag:   "-c developer_instructions={context_toml}",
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
			ReasoningFlag: "--reasoning {reasoning}",
			PermissionFlags: map[string]string{
				"readonly": "",
				"auto":     "",
				"full":     "--dangerously-skip-permissions",
			},
			DefaultModel:  "gemini-3-pro",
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
		} else if !os.IsNotExist(err) {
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

// BuildCommand compiles a harness + model + reasoning + permission into an argv slice without startup context.
func (r *HarnessRegistry) BuildCommand(harnessName, model, reasoning, permission string) ([]string, error) {
	return r.BuildCommandWithContext(harnessName, model, reasoning, permission, "", "")
}

// BuildCommandWithContext compiles a harness + model + reasoning + permission + optional silent startup context
// into an argv slice. Context values are substituted per-token so spaces are preserved intact.
func (r *HarnessRegistry) BuildCommandWithContext(harnessName, model, reasoning, permission, contextText, contextFile string) ([]string, error) {
	st, err := r.CheckInstalled(harnessName)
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
	if model == "" {
		model = h.DefaultModel
	}
	if reasoning == "" {
		reasoning = h.DefaultReason
	}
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
	}
	if h.CmdTemplate != "" {
		tokens := strings.Fields(h.CmdTemplate)
		var argv []string
		for _, tok := range tokens {
			if tok == "{extra_args}" {
				argv = append(argv, h.ExtraArgs...)
				continue
			}
			if tok == "{permission_flag}" {
				if permFlag != "" {
					argv = append(argv, strings.Fields(permFlag)...)
				}
				continue
			}
			argv = append(argv, expandToken(tok, h.Bin, model, reasoning, contextText, contextFile))
		}
		return argv, nil
	}

	argv := []string{h.Bin}
	if model != "" && model != "default" && h.ModelFlag != "" {
		for _, tok := range strings.Fields(h.ModelFlag) {
			argv = append(argv, expandToken(tok, h.Bin, model, reasoning, contextText, contextFile))
		}
	}
	if reasoning != "" && h.ReasoningFlag != "" {
		for _, tok := range strings.Fields(h.ReasoningFlag) {
			argv = append(argv, expandToken(tok, h.Bin, model, reasoning, contextText, contextFile))
		}
	}
	if permFlag != "" {
		argv = append(argv, strings.Fields(permFlag)...)
	}
	if contextFile != "" && h.ContextFileFlag != "" {
		for _, tok := range strings.Fields(h.ContextFileFlag) {
			argv = append(argv, expandToken(tok, h.Bin, model, reasoning, contextText, contextFile))
		}
	} else if contextText != "" && h.ContextFlag != "" {
		for _, tok := range strings.Fields(h.ContextFlag) {
			argv = append(argv, expandToken(tok, h.Bin, model, reasoning, contextText, contextFile))
		}
	}
	argv = append(argv, h.ExtraArgs...)
	return argv, nil
}

func expandToken(tok, bin, model, reasoning, contextText, contextFile string) string {
	tok = strings.ReplaceAll(tok, "{bin}", bin)
	tok = strings.ReplaceAll(tok, "{model}", model)
	tok = strings.ReplaceAll(tok, "{reasoning}", reasoning)
	tok = strings.ReplaceAll(tok, "{context_file}", contextFile)
	tok = strings.ReplaceAll(tok, "{context_text}", contextText)
	tok = strings.ReplaceAll(tok, "{context_toml}", strconv.Quote(contextText))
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
reasoning_flag = "--reasoning {reasoning}"
permission_readonly = ""
permission_auto = ""
permission_full = "--dangerously-skip-permissions"
default_model = "gemini-3-pro"
default_reasoning = "medium"
default_permission = "full"
extra_args = []

[harnesses.dsh]
display_name = "DeepSeek Harness"
bin = "dsh"
model_flag = "--model {model}"
reasoning_flag = "--reasoning {reasoning}"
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
permission_readonly = ""
permission_auto = ""
permission_full = ""
default_model = "default"
default_reasoning = "medium"
default_permission = "auto"
extra_args = []
`
}
