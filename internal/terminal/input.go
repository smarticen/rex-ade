package terminal

import (
	"bytes"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type EventKind int

const (
	EventKey EventKind = iota
	EventMouse
	EventResize
	EventPaste
	reportDark
	reportLight
)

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
	KeyCtrlR
	KeyCtrlU
	KeyDelete
)

type MouseAction int

const (
	MouseOther MouseAction = iota
	MouseLeftPress
	MouseWheelUp
	MouseWheelDown
)

// Event represents one user gesture. A paste is a single text event, never
// a sequence of shortcuts, even if the text contains newlines or Ctrl+C.
type Event struct {
	Kind   EventKind
	Key    KeyKind
	Rune   rune
	Text   string
	Mouse  MouseAction
	MouseX int // 1-based terminal column
	MouseY int // 1-based terminal row
}

const (
	pasteStart = "\x1b[200~"
	pasteEnd   = "\x1b[201~"
	maxPaste   = 64 << 10
)

var controlKeys = map[byte]KeyKind{
	'\r': KeyEnter, '\n': KeyEnter, '\t': KeyTab, 0x7f: KeyBackspace, 0x08: KeyBackspace,
	0x03: KeyCtrlC, 0x04: KeyCtrlD, 0x12: KeyCtrlR, 0x15: KeyCtrlU,
}

// ParseEvent decodes the next event, returning zero bytes consumed for a
// partial escape sequence or UTF-8 rune. The stream reader bounds pastes.
func ParseEvent(buf []byte) (Event, int) {
	if len(buf) == 0 {
		return Event{}, 0
	}
	if bytes.HasPrefix(buf, []byte(pasteStart)) {
		text := buf[len(pasteStart):]
		end := bytes.Index(text, []byte(pasteEnd))
		if end < 0 {
			return Event{}, 0
		}
		return pasteEvent(text[:end]), len(pasteStart) + end + len(pasteEnd)
	}
	if buf[0] == 0x1b {
		if len(buf) == 1 {
			return Event{}, 0
		}
		switch buf[1] {
		case '[', 'O':
			return parseCSI(buf)
		case 0x1b:
			return Event{Key: KeyEsc}, 1
		}
		// Consume unknown Alt combinations together, never as a shortcut.
		if !utf8.FullRune(buf[1:]) {
			return Event{}, 0
		}
		_, n := utf8.DecodeRune(buf[1:])
		return Event{}, n + 1
	}
	if k, ok := controlKeys[buf[0]]; ok {
		return Event{Key: k}, 1
	}
	if !utf8.FullRune(buf) {
		return Event{}, 0
	}
	r, size := utf8.DecodeRune(buf)
	if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || (r == utf8.RuneError && size == 1) {
		return Event{}, size
	}
	return Event{Rune: r}, size
}

func pasteEvent(text []byte) Event {
	if len(text) > maxPaste {
		text = text[:maxPaste]
	}
	// The byte limit may fall halfway through a multi-byte character.
	return Event{Kind: EventPaste, Text: Clean(strings.ToValidUTF8(string(text), ""))}
}

var finalKeys = map[byte]KeyKind{'A': KeyUp, 'B': KeyDown, 'C': KeyRight, 'D': KeyLeft, 'H': KeyHome, 'F': KeyEnd, 'Z': KeyShiftTab}
var tildeKeys = map[string]KeyKind{"1": KeyHome, "7": KeyHome, "4": KeyEnd, "8": KeyEnd, "5": KeyPgUp, "6": KeyPgDn, "3": KeyDelete}

func parseCSI(buf []byte) (Event, int) {
	if len(buf) < 3 {
		return Event{}, 0
	}
	if buf[1] == '[' && buf[2] == 'M' { // Legacy X10 mouse
		if len(buf) < 6 {
			return Event{}, 0
		}
		return mouseEvent(int(buf[3])-32, int(buf[4])-32, int(buf[5])-32, true), 6
	}
	for i := 2; i < len(buf); i++ {
		if i > 48 {
			return Event{}, i + 1
		}
		c := buf[i]
		if c < 0x40 || c > 0x7e {
			continue
		}
		n := i + 1
		if c == 'n' && buf[1] == '[' {
			switch string(buf[2:i]) {
			case "?997;1":
				return Event{Kind: reportDark}, n
			case "?997;2":
				return Event{Kind: reportLight}, n
			}
		}
		if k, ok := finalKeys[c]; ok {
			return Event{Key: k}, n
		}
		if c == '~' {
			return Event{Key: tildeKeys[string(buf[2:i])]}, n
		}
		if (c == 'M' || c == 'm') && buf[2] == '<' {
			parts := strings.Split(string(buf[3:i]), ";")
			if len(parts) == 3 {
				code, e1 := strconv.Atoi(parts[0])
				x, e2 := strconv.Atoi(parts[1])
				y, e3 := strconv.Atoi(parts[2])
				if e1 == nil && e2 == nil && e3 == nil {
					return mouseEvent(code, x, y, c == 'M'), n
				}
			}
			return Event{Kind: EventMouse}, n
		}
		return Event{}, n
	}
	return Event{}, 0
}

func mouseEvent(code, x, y int, press bool) Event {
	e := Event{Kind: EventMouse, MouseX: x, MouseY: y}
	if !press || x < 1 || y < 1 {
		return e
	}
	// Ignore mouse-up, drag and motion reports. Mask modifier bits.
	switch code &^ (4 | 8 | 16) {
	case 0:
		e.Mouse = MouseLeftPress
	case 64:
		e.Mouse = MouseWheelUp
	case 65:
		e.Mouse = MouseWheelDown
	}
	return e
}
