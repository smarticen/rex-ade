package terminal

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestParseEvent(t *testing.T) {
	for _, tt := range []struct {
		input string
		want  Event
	}{
		{"\x12", Event{Key: KeyCtrlR}},
		{"\x15", Event{Key: KeyCtrlU}},
		{"\x1b[3~", Event{Key: KeyDelete}},
		{"\x1b[1;5D", Event{Key: KeyLeft}},
		{"\x1bOF", Event{Key: KeyEnd}},
		{"\x1bd", Event{}},
		{"\u202e", Event{}},
		{"\u009b", Event{}},
		{"\x1b[<4;1;3M", Event{Kind: EventMouse, Mouse: MouseLeftPress, MouseX: 1, MouseY: 3}},
		{"\x1b[<32;1;3M", Event{Kind: EventMouse, MouseX: 1, MouseY: 3}},
		{"\x1b[<0;1;3m", Event{Kind: EventMouse, MouseX: 1, MouseY: 3}},
		{pasteStart + "yd\nq" + pasteEnd, Event{Kind: EventPaste, Text: "yd q"}},
	} {
		got, n := ParseEvent([]byte(tt.input + "q"))
		if n != len(tt.input) || got != tt.want {
			t.Errorf("ParseEvent(%q) = %+v, %d; want %+v, %d", tt.input, got, n, tt.want, len(tt.input))
		}
	}
	for _, partial := range []string{"", "\x1b", "\x1b[", "\x1b[<0;1", "\x1b[M!", "\xe4\xb8", pasteStart + "q"} {
		if _, n := ParseEvent([]byte(partial)); n != 0 {
			t.Errorf("consumed %d bytes of incomplete %q", n, partial)
		}
	}
}

func readAllEvents(t *testing.T, wire string, step int) []Event {
	t.Helper()
	chunks := make(chan []byte, len(wire)/step+1)
	for len(wire) > step {
		chunks <- []byte(wire[:step])
		wire = wire[step:]
	}
	chunks <- []byte(wire)
	close(chunks)
	events := make(chan Event)
	done := make(chan struct{})
	defer close(done)
	go decodeEvents(chunks, events, done)
	deadline := time.After(3 * time.Second)
	var all []Event
	for {
		select {
		case <-deadline:
			t.Fatal("input reader did not close after EOF")
		case ev, ok := <-events:
			if !ok {
				return all
			}
			all = append(all, ev)
		}
	}
}

func TestFragmentedPasteAndKeys(t *testing.T) {
	wire := "中\x1bOA" + pasteStart + "d\r\ny\tq\x03\x1b[2J👩🏽‍💻" + pasteEnd + "\x1b[<0;12;3m\x12\x1b"
	want := []Event{
		{Rune: '中'}, {Key: KeyUp}, {Kind: EventPaste, Text: "d y q👩🏽‍💻"}, {Key: KeyCtrlR}, {Key: KeyEsc},
	}
	for _, step := range []int{len(wire), 17, 3, 1} {
		if got := readAllEvents(t, wire, step); !reflect.DeepEqual(got, want) {
			t.Errorf("split input emitted %+v, want %+v", got, want)
		}
	}
}

func TestOversizedOrIncompletePasteCannotInvokeShortcuts(t *testing.T) {
	text := strings.Repeat("A", maxPaste-1)
	wire := pasteStart + text + "中" + strings.Repeat("dyq", maxPaste) + pasteEnd + "x"
	got := readAllEvents(t, wire, 4096)
	if len(got) != 2 || got[0] != (Event{Kind: EventPaste, Text: text}) || got[1] != (Event{Rune: 'x'}) {
		t.Fatalf("oversized paste escaped its bounds, %d events", len(got))
	}
	if got := readAllEvents(t, pasteStart+"d y q\x03\n\x1b", 2); len(got) != 0 {
		t.Fatalf("aborted paste emitted commands %+v", got)
	}
}

func TestEscapeAndSlowPaste(t *testing.T) {
	chunks := make(chan []byte, 1)
	events := make(chan Event, 2)
	done := make(chan struct{})
	defer close(done)
	go decodeEvents(chunks, events, done)
	chunks <- []byte("\x1b")
	select {
	case e := <-events:
		if e.Key != KeyEsc {
			t.Fatalf("standalone Esc produced %+v", e)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("standalone Esc blocked")
	}
	chunks <- []byte("\x1b[20")
	select {
	case ev := <-events:
		t.Fatalf("partial paste opener produced %+v", ev)
	case <-time.After(70 * time.Millisecond):
	}
	chunks <- []byte("0~y" + pasteEnd)
	close(chunks)
	if ev := <-events; ev != (Event{Kind: EventPaste, Text: "y"}) {
		t.Fatalf("expected a single paste, got %+v", ev)
	}
}
