package terminal

import (
	"strings"
	"testing"
)

func TestLightBackground(t *testing.T) {
	for _, tc := range []struct {
		theme, bg string
		light     bool
	}{
		{"", "", false}, {"", "15;0", false}, {"", "0;15", true}, {"", "0;default;7", true},
		{"dark", "0;15", false}, {"LIGHT", "15;0", true},
	} {
		if got := lightBackground(tc.theme, tc.bg); got != tc.light {
			t.Errorf("lightBackground(%q, %q) = %v", tc.theme, tc.bg, got)
		}
	}
}

func TestBandRestoresBackgroundAndClipsGraphemes(t *testing.T) {
	inside := Style(true, Text+Bold, " App ") + " 中" + Style(true, Good, "●")
	got := Band(true, Surface, inside, 11)
	if StripANSI(got) != " App  中●  " || !strings.Contains(got, Reset+Surface+" 中") ||
		!strings.HasSuffix(got, Reset) || filter(got, styledLine) != got {
		t.Fatalf("band = %q", got)
	}
	if s := Band(false, Surface, " App "+" 中", 7); s != " App   " {
		t.Fatalf("narrow colorless band = %q", s)
	}
}

func TestRexAppearanceQueryIsExplicitAndNeverACommand(t *testing.T) {
	t.Setenv("REX_BLOCK", "block")
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("NO_COLOR", "")
	t.Setenv("REX_ADE_THEME", "")
	if !autoAppearance() {
		t.Fatal("did not request Rex appearance")
	}
	for data, kind := range map[string]EventKind{"\x1b[?997;1n": reportDark, "\x1b[?997;2n": reportLight} {
		ev, n := ParseEvent([]byte(data + "d"))
		if n != len(data) || ev.Kind != kind || ev.Rune != 0 {
			t.Fatal(ev, n)
		}
	}
	for _, pref := range []string{"dark", "LIGHT"} {
		t.Setenv("REX_ADE_THEME", pref)
		if autoAppearance() {
			t.Fatal("overrode explicit preference")
		}
	}
	t.Setenv("REX_ADE_THEME", "")
	t.Setenv("REX_BLOCK", "")
	if autoAppearance() {
		t.Fatal("queried outside Rex")
	}
	t.Setenv("REX_BLOCK", "b")
	t.Setenv("NO_COLOR", "1")
	if autoAppearance() {
		t.Fatal("queried without color")
	}
	for _, code := range []string{Subtle, Muted, Good, Warn, Bad, Accent, Surface, SelectionBG, Rule, BoardTile, WorkerTile} {
		if otherAppearance().Replace(code) == code {
			t.Fatalf("unmapped %q", code)
		}
	}
	for _, code := range []string{Canvas, Text, Selected, Reset} {
		if otherAppearance().Replace(code) != code {
			t.Fatalf("changed %q", code)
		}
	}
}

func TestForwardThemePreservesRexDetectionUnlessExplicitlyOverridden(t *testing.T) {
	t.Setenv("COLORFGBG", "0;15")
	t.Setenv("REX_ADE_THEME", "auto")
	t.Setenv("NO_COLOR", "")
	env := map[string]string{}
	ForwardTheme(env)
	if env["COLORFGBG"] != "0;15" || env["REX_ADE_THEME"] != "" {
		t.Fatal(env)
	}
	t.Setenv("REX_ADE_THEME", "DARK")
	t.Setenv("NO_COLOR", "true")
	env = map[string]string{}
	ForwardTheme(env)
	if env["REX_ADE_THEME"] != "dark" || env["NO_COLOR"] != "1" {
		t.Fatal(env)
	}
}
