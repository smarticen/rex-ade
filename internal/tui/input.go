package tui

import (
	"io"
	"strconv"
	"time"
	"unicode/utf8"
)

// EventKind identifies the type of terminal event.
type EventKind int

const (
	EventKey EventKind = iota
	EventMouse
	EventResize
)

// KeyKind identifies special non-printable keys and control keys.
type KeyKind int

const (
	KeyRune KeyKind = iota
	KeyUp
	KeyDown
	KeyLeft
	KeyRight
	KeyEnter
	KeyEsc
	KeyBackspace
	KeyTab
	KeyShiftTab
	KeyHome
	KeyEnd
	KeyPgUp
	KeyPgDn
	KeyCtrlC
	KeyCtrlD
)

// MouseAction describes a mouse click or wheel event.
type MouseAction int

const (
	MouseOther MouseAction = iota
	MouseLeftPress
	MouseWheelUp
	MouseWheelDown
)

// Event represents a single parsed key, mouse, or resize event.
type Event struct {
	Kind   EventKind
	Key    KeyKind
	Rune   rune
	Mouse  MouseAction
	MouseX int // 1-based terminal column
	MouseY int // 1-based terminal row
}

// ParseEvent decodes one terminal input event from the prefix of buf.
// Returns (event, bytesConsumed). If buf contains an incomplete escape or UTF-8
// sequence, returns bytesConsumed == 0 so callers can wait for more bytes.
func ParseEvent(buf []byte) (Event, int) {
	if len(buf) == 0 {
		return Event{}, 0
	}
	b := buf[0]

	if b == 0x1b {
		if len(buf) == 1 {
			return Event{}, 0
		}
		switch buf[1] {
		case '[':
			return parseCSI(buf)
		case 'O':
			if len(buf) < 3 {
				return Event{}, 0
			}
			switch buf[2] {
			case 'A':
				return Event{Kind: EventKey, Key: KeyUp}, 3
			case 'B':
				return Event{Kind: EventKey, Key: KeyDown}, 3
			case 'C':
				return Event{Kind: EventKey, Key: KeyRight}, 3
			case 'D':
				return Event{Kind: EventKey, Key: KeyLeft}, 3
			case 'H':
				return Event{Kind: EventKey, Key: KeyHome}, 3
			case 'F':
				return Event{Kind: EventKey, Key: KeyEnd}, 3
			default:
				return Event{Kind: EventKey, Key: KeyEsc}, 1
			}
		default:
			return Event{Kind: EventKey, Key: KeyEsc}, 1
		}
	}

	switch b {
	case '\r', '\n':
		return Event{Kind: EventKey, Key: KeyEnter}, 1
	case '\t':
		return Event{Kind: EventKey, Key: KeyTab}, 1
	case 0x7f, 0x08:
		return Event{Kind: EventKey, Key: KeyBackspace}, 1
	case 0x03:
		return Event{Kind: EventKey, Key: KeyCtrlC}, 1
	case 0x04:
		return Event{Kind: EventKey, Key: KeyCtrlD}, 1
	}

	if b < 0x20 {
		return Event{Kind: EventKey, Key: KeyRune, Rune: 0}, 1
	}
	if b < utf8.RuneSelf {
		return Event{Kind: EventKey, Key: KeyRune, Rune: rune(b)}, 1
	}
	if !utf8.FullRune(buf) {
		return Event{}, 0
	}
	r, size := utf8.DecodeRune(buf)
	if r == utf8.RuneError && size == 1 {
		return Event{Kind: EventKey, Key: KeyRune, Rune: 0}, 1
	}
	return Event{Kind: EventKey, Key: KeyRune, Rune: r}, size
}

func parseCSI(buf []byte) (Event, int) {
	if len(buf) < 3 {
		return Event{}, 0
	}
	// SGR mouse: ESC [ < Cb ; Cx ; Cy (M|m)
	if buf[2] == '<' {
		return parseSGRMouse(buf)
	}
	// Legacy X10 mouse: ESC [ M Cb Cx Cy
	if buf[2] == 'M' {
		if len(buf) < 6 {
			return Event{}, 0
		}
		cb := int(buf[3]) - 32
		cx := int(buf[4]) - 32
		cy := int(buf[5]) - 32
		return mouseEvent(cb, cx, cy, true), 6
	}

	// Scan CSI parameter/intermediate bytes until final byte in 0x40..0x7E.
	end := -1
	for i := 2; i < len(buf); i++ {
		if buf[i] >= 0x40 && buf[i] <= 0x7e {
			end = i
			break
		}
		if i-2 > 32 {
			return Event{Kind: EventKey, Key: KeyEsc}, 1
		}
	}
	if end < 0 {
		return Event{}, 0
	}
	final := buf[end]
	params := string(buf[2:end])
	consumed := end + 1

	switch final {
	case 'A':
		return Event{Kind: EventKey, Key: KeyUp}, consumed
	case 'B':
		return Event{Kind: EventKey, Key: KeyDown}, consumed
	case 'C':
		return Event{Kind: EventKey, Key: KeyRight}, consumed
	case 'D':
		return Event{Kind: EventKey, Key: KeyLeft}, consumed
	case 'H':
		return Event{Kind: EventKey, Key: KeyHome}, consumed
	case 'F':
		return Event{Kind: EventKey, Key: KeyEnd}, consumed
	case 'Z':
		return Event{Kind: EventKey, Key: KeyShiftTab}, consumed
	case '~':
		switch params {
		case "1", "7":
			return Event{Kind: EventKey, Key: KeyHome}, consumed
		case "4", "8":
			return Event{Kind: EventKey, Key: KeyEnd}, consumed
		case "5":
			return Event{Kind: EventKey, Key: KeyPgUp}, consumed
		case "6":
			return Event{Kind: EventKey, Key: KeyPgDn}, consumed
		}
	}
	return Event{Kind: EventKey, Key: KeyRune, Rune: 0}, consumed
}

func parseSGRMouse(buf []byte) (Event, int) {
	end := -1
	for i := 3; i < len(buf); i++ {
		if buf[i] == 'M' || buf[i] == 'm' {
			end = i
			break
		}
		if i-3 > 32 {
			return Event{Kind: EventKey, Key: KeyEsc}, 1
		}
	}
	if end < 0 {
		return Event{}, 0
	}
	press := buf[end] == 'M'
	consumed := end + 1
	parts := splitSemicolon(buf[3:end])
	if len(parts) != 3 {
		return Event{Kind: EventMouse, Mouse: MouseOther}, consumed
	}
	cb, err1 := strconv.Atoi(parts[0])
	cx, err2 := strconv.Atoi(parts[1])
	cy, err3 := strconv.Atoi(parts[2])
	if err1 != nil || err2 != nil || err3 != nil {
		return Event{Kind: EventMouse, Mouse: MouseOther}, consumed
	}
	return mouseEvent(cb, cx, cy, press), consumed
}

func mouseEvent(cb, cx, cy int, press bool) Event {
	action := MouseOther
	if press {
		// Ignore drag/motion bit (32) unless wheel event.
		switch {
		case cb == 64:
			action = MouseWheelUp
		case cb == 65:
			action = MouseWheelDown
		case cb&64 == 0 && cb&32 == 0 && cb&3 == 0:
			action = MouseLeftPress
		}
	}
	return Event{
		Kind:   EventMouse,
		Mouse:  action,
		MouseX: cx,
		MouseY: cy,
	}
}

func splitSemicolon(b []byte) []string {
	var out []string
	start := 0
	for i := 0; i < len(b); i++ {
		if b[i] == ';' {
			out = append(out, string(b[start:i]))
			start = i + 1
		}
	}
	out = append(out, string(b[start:]))
	return out
}

// StartInputReader reads terminal events from r in a background goroutine.
// A short timeout disambiguates a lone ESC press from multi-byte escape sequences.
func StartInputReader(r io.Reader) (<-chan Event, func()) {
	rawCh := make(chan []byte, 32)
	events := make(chan Event, 32)
	done := make(chan struct{})

	go func() {
		defer close(rawCh)
		tmp := make([]byte, 256)
		for {
			n, err := r.Read(tmp)
			if n > 0 {
				cp := make([]byte, n)
				copy(cp, tmp[:n])
				select {
				case rawCh <- cp:
				case <-done:
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()

	go func() {
		defer close(events)
		var buf []byte
		var escTimer *time.Timer
		var escCh <-chan time.Time

		stopEsc := func() {
			if escTimer != nil {
				escTimer.Stop()
				escTimer = nil
				escCh = nil
			}
		}
		defer stopEsc()

		flush := func() {
			for len(buf) > 0 {
				ev, n := ParseEvent(buf)
				if n == 0 {
					break
				}
				buf = buf[n:]
				if ev.Kind == EventKey && ev.Key == KeyRune && ev.Rune == 0 {
					continue
				}
				if ev.Kind == EventMouse && ev.Mouse == MouseOther {
					continue
				}
				select {
				case events <- ev:
				case <-done:
					return
				}
			}
			if len(buf) > 0 && buf[0] == 0x1b {
				if escTimer == nil {
					escTimer = time.NewTimer(25 * time.Millisecond)
					escCh = escTimer.C
				} else {
					if !escTimer.Stop() {
						select {
						case <-escTimer.C:
						default:
						}
					}
					escTimer.Reset(25 * time.Millisecond)
				}
			} else {
				stopEsc()
			}
		}

		for {
			select {
			case <-done:
				return
			case chunk, ok := <-rawCh:
				if !ok {
					if len(buf) > 0 && buf[0] == 0x1b {
						select {
						case events <- Event{Kind: EventKey, Key: KeyEsc}:
						case <-done:
						}
					}
					return
				}
				buf = append(buf, chunk...)
				flush()
			case <-escCh:
				escTimer = nil
				escCh = nil
				if len(buf) > 0 && buf[0] == 0x1b {
					buf = buf[1:]
					select {
					case events <- Event{Kind: EventKey, Key: KeyEsc}:
					case <-done:
						return
					}
					flush()
				}
			}
		}
	}()

	stopped := false
	return events, func() {
		if !stopped {
			stopped = true
			close(done)
		}
	}
}
