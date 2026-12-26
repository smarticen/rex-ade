package terminal

import (
	"fmt"
	"os"
	"strings"
)

const (
	Reset = "\x1b[0m"
	Bold  = "\x1b[1m"
)

// Read the palette once, before the first frame. A terminal may advertise
// its light background through COLORFGBG. Explicit preference wins.
func lightBackground(theme, fgbg string) bool {
	switch strings.ToLower(theme) {
	case "light":
		return true
	case "dark":
		return false
	}
	switch fgbg[strings.LastIndexByte(fgbg, ';')+1:] {
	case "7", "15":
		return true
	}
	return false
}

var light = lightBackground(os.Getenv("REX_ADE_THEME"), os.Getenv("COLORFGBG"))

// Keep Rex's foreground and background. Secondary text and the small
// number of tinted surfaces depend on the appearance of the current pane.
// Renderers can share immutable styles even if a terminal reports its
// actual scheme after the initial frame.
const (
	Text   = "\x1b[39m"
	Canvas = "\x1b[49m"
)

var alternateTones []string

func tone(layer, dark, bright int) string {
	sgr := func(rgb int) string {
		return fmt.Sprintf("\x1b[%d;2;%d;%d;%dm", layer, rgb>>16, rgb>>8&255, rgb&255)
	}
	a, b := sgr(dark), sgr(bright)
	if light {
		a, b = b, a
	}
	if a != b {
		alternateTones = append(alternateTones, a, b)
	}
	return a
}

var (
	Subtle = tone(38, 0xc5c9d0, 0x404550)
	Muted  = tone(38, 0xaab1bb, 0x59616e)
	Rule   = tone(38, 0x43474e, 0xc8cbd1)
	Accent = tone(38, 0x78b6ff, 0x005bbb)
	Info   = Accent
	Good   = tone(38, 0x66cf98, 0x137445)
	Warn   = tone(38, 0xf0b766, 0x925100)
	Bad    = tone(38, 0xff8982, 0xb52822)

	Surface     = tone(48, 0x22252b, 0xf1f2f4)
	SelectionBG = tone(48, 0x233d5b, 0xdcecff)
	Selected    = "\x1b[48;2;20;99;202m\x1b[38;2;255;255;255m"
	BoardTile   = tone(48, 0x2d3138, 0xe5e7eb) + Subtle
	LeadTile    = SelectionBG + Text
	WorkerTile  = tone(48, 0x363b43, 0xe0e3e9) + Subtle
	Key         = Accent
	SearchMatch = Bold + "\x1b[4m"
)

func ColorEnabled() bool {
	return os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb"
}

func Style(enabled bool, code, s string) string {
	if !enabled || code == "" || s == "" {
		return s
	}
	return code + s + Reset
}

// Band places an already styled line on a continuous background. A nested
// foreground (or highlighted button) must not leave holes after its reset.
func Band(enabled bool, background, line string, width int) string {
	s := PadRight(Clip(line, width), width)
	if !enabled || background == "" || s == "" {
		return s
	}
	s = strings.TrimSuffix(s, Reset)
	return background + strings.ReplaceAll(s, Reset, Reset+background) + Reset
}

// ForwardTheme scopes display preferences to ADE's own child terminals.
// The Rex server may have started with a different environment.
func ForwardTheme(env map[string]string) {
	if env == nil {
		return
	}
	if os.Getenv("NO_COLOR") != "" {
		env["NO_COLOR"] = "1"
	}
	switch pref := strings.ToLower(os.Getenv("REX_ADE_THEME")); pref {
	case "dark", "light":
		env["REX_ADE_THEME"] = pref
	default:
		// A shell's color hint can be stale when a layer opens in another
		// client. Leave the actual Rex appearance query enabled.
		if hint := os.Getenv("COLORFGBG"); hint != "" {
			env["COLORFGBG"] = hint
		}
	}
}
