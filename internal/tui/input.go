package tui

import (
	"os"

	"github.com/smarticen/rex-ade/internal/terminal"
)

// Preserve the picker model's public event vocabulary. All readers, parsers
// and screen modes are owned by terminal and shared with the workflow board.
type Event = terminal.Event
type EventKind = terminal.EventKind
type KeyKind = terminal.KeyKind
type MouseAction = terminal.MouseAction

const (
	EventKey       = terminal.EventKey
	EventMouse     = terminal.EventMouse
	EventResize    = terminal.EventResize
	EventPaste     = terminal.EventPaste
	KeyRune        = terminal.KeyRune
	KeyUp          = terminal.KeyUp
	KeyDown        = terminal.KeyDown
	KeyLeft        = terminal.KeyLeft
	KeyRight       = terminal.KeyRight
	KeyEnter       = terminal.KeyEnter
	KeyEsc         = terminal.KeyEsc
	KeyBackspace   = terminal.KeyBackspace
	KeyTab         = terminal.KeyTab
	KeyShiftTab    = terminal.KeyShiftTab
	KeyHome        = terminal.KeyHome
	KeyEnd         = terminal.KeyEnd
	KeyPgUp        = terminal.KeyPgUp
	KeyPgDn        = terminal.KeyPgDn
	KeyCtrlC       = terminal.KeyCtrlC
	KeyCtrlD       = terminal.KeyCtrlD
	KeyCtrlR       = terminal.KeyCtrlR
	KeyCtrlU       = terminal.KeyCtrlU
	KeyDelete      = terminal.KeyDelete
	MouseOther     = terminal.MouseOther
	MouseLeftPress = terminal.MouseLeftPress
	MouseWheelUp   = terminal.MouseWheelUp
	MouseWheelDown = terminal.MouseWheelDown
)

func ParseEvent(b []byte) (Event, int) { return terminal.ParseEvent(b) }
func IsTerminal(f *os.File) bool       { return terminal.IsInteractive(f) }
