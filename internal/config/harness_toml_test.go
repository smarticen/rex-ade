package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func registryFromText(t *testing.T, text string) (*HarnessRegistry, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "harnesses.toml")
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	return LoadHarnessRegistry(path, func(bin string) (string, error) { return bin, nil })
}

func TestHarnessDefaultsMatchReferenceFile(t *testing.T) {
	reference, err := os.ReadFile(filepath.Join("..", "..", "templates", "harnesses.toml"))
	if err != nil {
		t.Fatal(err)
	}
	generated, err := ParseHarnessesTOML(DefaultHarnessesTOML())
	if err != nil {
		t.Fatal(err)
	}
	shipped, err := ParseHarnessesTOML(string(reference))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(generated, shipped) {
		t.Fatal("doctor configuration differs from templates/harnesses.toml")
	}
	defaults := BuiltinHarnesses()
	if len(generated) != len(defaults) || len(defaults) != 6 {
		t.Fatal("missing built-in harness")
	}
	for name, h := range defaults {
		h.InstallHint = "" // install hints are not part of the reference file
		if !reflect.DeepEqual(generated[name], h) {
			t.Errorf("default %q does not survive a TOML round trip", name)
		}
	}
}

func TestQuotedHarnessOptions(t *testing.T) {
	config := `
[unrelated]
enabled = true

[harnesses.custom]
display_name = "A \"quoted\" # name" # outside
bin = 'C:\Local Tools\custom.exe'
aliases = ["local", 'c#']
extra_args = [
  "--list=a,b", "prefix # suffix", # a comment
  "two words", "", 'C:\tmp\', # a literal backslash
  "quote: \"hi\"",
]
steer = true

[harnesses.claude]
aliases = []
model_flag = ""
steer = false
`
	reg, err := registryFromText(t, config)
	if err != nil {
		t.Fatal(err)
	}
	h, ok := reg.Resolve(" C# ")
	if !ok || h.DisplayName != `A "quoted" # name` || !h.SupportsSteer() {
		t.Fatal("incorrect quoted fields", h)
	}
	argv, err := reg.BuildCommand("LOCAL", "", "", "")
	want := []string{`C:\Local Tools\custom.exe`, "--list=a,b", "prefix # suffix", "two words", "", `C:\tmp\`, `quote: "hi"`}
	if err != nil || !reflect.DeepEqual(argv, want) {
		t.Fatalf("quoted arguments = %#v, want %#v (%v)", argv, want, err)
	}
	if _, exists := reg.Resolve("claude-code"); exists {
		t.Fatal("empty aliases should clear the built-in alias list")
	}
	h, _ = reg.Resolve("claude")
	if h.ModelFlag != "" || h.SupportsSteer() || h.DefaultPerm != "full" || h.ReasoningFlag != "--effort {reasoning}" {
		t.Fatal("explicit empty overrides or inherited defaults changed", h)
	}
}

func TestInvalidHarnessOptionsReportLine(t *testing.T) {
	for _, raw := range []string{
		`display_name = "unterminated`, `model_flag = 'no end`,
		`aliases = "bad"`, `aliases = ["a",,"b"]`, `extra_args = ["missing"`,
		`steer = perhaps`, `bin = "x\u0000"`, `default_permission = "made-up"`,
		`permission_reedonly = "--safe"`, `[harnesses.custom]`, `[harnesses.]`,
		`missing-value =`, "bin = 'a'\nbin = 'b'",
	} {
		if _, err := ParseHarnessesTOML("[harnesses.custom]\n" + raw); err == nil || !strings.Contains(err.Error(), "line ") {
			t.Errorf("expected a line-specific error for %q, got %v", raw, err)
		}
	}
}

func TestHarnessAliasesCannotShadowOtherEngines(t *testing.T) {
	for _, raw := range []string{
		"[harnesses.other]\naliases = [' CODEX ']",
		"[harnesses.claude-code]\nbin = 'other'",
		"[harnesses.CoDeX]\nbin = 'other'",
		"[harnesses.x]\naliases = ['same']\n[harnesses.y]\naliases = ['Same']",
		"[harnesses.x]\naliases = ['  ']",
	} {
		if _, err := registryFromText(t, raw); err == nil {
			t.Errorf("ambiguous or empty alias was accepted in %s", raw)
		}
	}
}

func TestResolveReturnsDetachedDefinition(t *testing.T) {
	reg, err := registryFromText(t, "[harnesses.claude]\nextra_args = ['--example']")
	if err != nil {
		t.Fatal(err)
	}
	one, _ := reg.Resolve("claude")
	one.Aliases[0] = "new"
	one.ExtraArgs[0] = "changed"
	one.PermissionFlags["readonly"] = "changed"
	*one.Steer = false

	two, ok := reg.Resolve("claude-code")
	if !ok || two.Aliases[0] != "claude-code" || two.ExtraArgs[0] != "--example" || two.PermissionFlags["readonly"] != "--permission-mode plan" || !two.SupportsSteer() {
		t.Fatalf("a caller mutated subsequent lookups: %+v", two)
	}
}

func FuzzHarnessLiteralArguments(f *testing.F) {
	for _, seed := range []string{"", "a,#b", "{context_toml} {session_id}", "quotes \"'\\", "中文 👩🏽‍💻\r\n\x7f", "α\tβ"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		if !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
			t.Skip()
		}
		harnesses, err := ParseHarnessesTOML("[harnesses.tool]\nbin = 'tool'\nextra_args = [" + quoteContext(text) + "]")
		if err != nil {
			t.Fatal(err)
		}
		argv, err := expandCommand("{bin} {context_text} {extra_args}", harnesses["tool"], CommandOptions{ContextText: text}, nil)
		if err != nil || !reflect.DeepEqual(argv, []string{"tool", text, text}) {
			t.Fatalf("argument changed from %q to %#v (%v)", text, argv, err)
		}
	})
}

func TestLaunchRegistryRejectsUnavailableConfiguration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "harnesses.toml")
	if _, err := LoadLaunchRegistry(path); err != nil {
		t.Fatal("missing optional file", err)
	}
	if err := os.Symlink(path+".missing", path); err != nil {
		t.Skip(err)
	}
	if _, err := LoadLaunchRegistry(path); err == nil {
		t.Fatal("silently substituted default permissions for broken configuration")
	}
}
