package display

import (
	"testing"

	"github.com/smarticen/rex-ade/internal/rex"
)

func TestActivityPrioritizesActionableState(t *testing.T) {
	for _, tc := range []struct {
		status      rex.ProgramStatus
		phase, want string
	}{
		{"unavailable", "working", "Offline"},
		{rex.StatusBlocked, "failed", "Failed"},
		{rex.StatusIdle, "blocked", "Blocked"},
		{rex.StatusBlocked, "working", "Blocked"},
		{rex.StatusWorking, "ready", "Working"},
		{rex.StatusIdle, "accepted", "Working"},
		{rex.StatusIdle, "ready", "Idle"},
		{rex.StatusIdle, "completed", "Done"},
		{rex.StatusDone, "ready", "Done"},
		{rex.StatusUnknown, "ready", "Unknown"},
		{"unrecognized", "untrusted", "Unknown"},
	} {
		got := MemberActivity(tc.status, tc.phase)
		if got.Label != tc.want || got.Glyph == "" || got.Tone == "" {
			t.Fatalf("%s %q = %+v", tc.status, tc.phase, got)
		}
	}
}
