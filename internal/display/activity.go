package display

import (
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/terminal"
)

// Activity is a presentation of the member's current state. It never
// determines whether delivering input to a pane is safe.
type Activity struct {
	Glyph, Label, Tone string
}

var (
	Failed  = Activity{"×", "Failed", terminal.Bad}
	Blocked = Activity{"!", "Blocked", terminal.Warn}
	Offline = Activity{"?", "Offline", terminal.Muted}
	Standby = Activity{"○", "Standby", terminal.Muted}
)

// MemberActivity gives the board, Rex picker and terminal one priority
// order. Only known state names can reach a native prompt.
func MemberActivity(live rex.ProgramStatus, phase string) Activity {
	switch {
	case live == "unavailable":
		return Offline
	case phase == "failed":
		return Failed
	case live == rex.StatusBlocked || phase == "blocked":
		return Blocked
	case live == rex.StatusWorking || phase == "working" || phase == "accepted":
		return Activity{"●", "Working", terminal.Good}
	case live == rex.StatusDone || phase == "completed":
		return Activity{"✓", "Done", terminal.Good}
	case live == rex.StatusIdle:
		return Activity{"○", "Idle", terminal.Subtle}
	case live != rex.StatusUnknown && phase == "ready":
		return Activity{"○", "Ready", terminal.Subtle}
	default:
		return Activity{"?", "Unknown", terminal.Muted}
	}
}
