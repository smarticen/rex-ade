package config

import (
	"fmt"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"
	"unicode"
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

// SupportsSteer reports whether this harness accepts mid-turn input while working.
func (h Harness) SupportsSteer() bool {
	return h.Steer != nil && *h.Steer
}

// SupportsContext checks the selected launch template. A flag definition that
// the template does not use cannot deliver the lead's startup instructions.
func (h Harness) SupportsContext() bool {
	if h.CmdTemplate == "" {
		return h.ContextFlag != "" || h.ContextFileFlag != ""
	}
	return strings.Contains(h.CmdTemplate, "{context_text}") ||
		strings.Contains(h.CmdTemplate, "{context_toml}") ||
		strings.Contains(h.CmdTemplate, "{context_file}") ||
		h.ContextFlag != "" && strings.Contains(h.CmdTemplate, "{context_flag}") ||
		h.ContextFileFlag != "" && strings.Contains(h.CmdTemplate, "{context_file_flag}")
}

// HarnessRegistry stores whitelisted harnesses and resolves aliases & local availability.
type HarnessRegistry struct {
	names     []string
	harnesses map[string]Harness
	aliases   map[string]string
	lookPath  LookPathFunc
}

// LoadHarnessRegistry overlays explicitly configured keys on the built-ins.
// An omitted key inherits its default, while e.g. aliases = [] clears it.
func LoadHarnessRegistry(cfgPath string, lookPath LookPathFunc) (*HarnessRegistry, error) {
	return loadRegistry(cfgPath, lookPath, false)
}

// LoadLaunchRegistry never substitutes built-in launch permissions for a
// present but unreadable user file. Sandboxed mailbox clients may still use
// the optional registry above to talk to already-running peers.
func LoadLaunchRegistry(cfgPath string) (*HarnessRegistry, error) {
	return loadRegistry(cfgPath, nil, true)
}

func loadRegistry(cfgPath string, lookPath LookPathFunc, strict bool) (*HarnessRegistry, error) {
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	reg := &HarnessRegistry{
		harnesses: BuiltinHarnesses(),
		aliases:   map[string]string{},
		lookPath:  lookPath,
	}
	if cfgPath != "" {
		data, err := os.ReadFile(cfgPath)
		switch {
		case err == nil:
			if err := parseHarnesses(string(data), reg.harnesses); err != nil {
				return nil, fmt.Errorf("parse %s: %w", cfgPath, err)
			}
		case os.IsNotExist(err):
			if strict {
				if _, statErr := os.Lstat(cfgPath); !os.IsNotExist(statErr) {
					return nil, err // e.g. a dangling symlink
				}
			}
		case strict || !os.IsPermission(err):
			return nil, err
		}
	}

	// Reserve canonical names first. An alias cannot replace another engine,
	// even when the file order or Go's map iteration order changes.
	reg.names = slices.Sorted(maps.Keys(reg.harnesses))
	for _, name := range reg.names {
		if err := reg.bind(name, name); err != nil {
			return nil, err
		}
	}
	for _, name := range reg.names {
		h := reg.harnesses[name]
		if h.Bin == "" {
			h.Bin = name
		}
		if h.DisplayName == "" {
			h.DisplayName = name
		}
		for _, alias := range h.Aliases {
			if err := reg.bind(name, alias); err != nil {
				return nil, err
			}
		}
		reg.harnesses[name] = h
	}
	return reg, nil
}

func harnessKey(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func (r *HarnessRegistry) bind(name, alias string) error {
	key := harnessKey(alias)
	if key == "" || strings.IndexFunc(alias, unicode.IsControl) >= 0 {
		return fmt.Errorf("invalid alias %q for harness %q", alias, name)
	}
	if other, exists := r.aliases[key]; exists && other != name {
		return fmt.Errorf("harness name or alias %q conflicts between %q and %q", key, other, name)
	}
	r.aliases[key] = name
	return nil
}

// Resolve returns a detached definition so callers cannot mutate later launches.
func (r *HarnessRegistry) Resolve(name string) (Harness, bool) {
	canon, ok := r.aliases[harnessKey(name)]
	if !ok {
		return Harness{}, false
	}
	h := r.harnesses[canon]
	h.Aliases = slices.Clone(h.Aliases)
	h.ExtraArgs = slices.Clone(h.ExtraArgs)
	if h.Steer != nil {
		h.Steer = new(*h.Steer)
	}
	h.PermissionFlags = maps.Clone(h.PermissionFlags)
	return h, true
}

// SupportsSteer reports whether this engine accepts input while working.
func (r *HarnessRegistry) SupportsSteer(name string) bool {
	if r == nil {
		return false
	}
	return r.harnesses[r.aliases[harnessKey(name)]].SupportsSteer()
}

// CheckInstalled checks whether a registered engine is present on PATH.
func (r *HarnessRegistry) CheckInstalled(name string) (HarnessStatus, error) {
	h, ok := r.Resolve(name)
	if !ok {
		return HarnessStatus{}, fmt.Errorf("harness %q is not registered in harnesses.toml whitelist", name)
	}
	binPath, err := r.lookPath(h.Bin)
	if err != nil {
		return HarnessStatus{Harness: h}, nil
	}
	return HarnessStatus{Harness: h, Installed: true, BinPath: binPath}, nil
}

// DetectAll resolves live installation status in deterministic order.
func (r *HarnessRegistry) DetectAll() []HarnessStatus {
	out := make([]HarnessStatus, 0, len(r.names))
	for _, name := range r.names {
		st, _ := r.CheckInstalled(name)
		out = append(out, st)
	}
	return out
}

// InstalledNames returns the sorted names of installed harnesses.
func (r *HarnessRegistry) InstalledNames() []string {
	var out []string
	for _, st := range r.DetectAll() {
		if st.Installed {
			out = append(out, st.Harness.Name)
		}
	}
	return out
}
