package terminal

import (
	"bytes"
	"os"
	"sync"
	"time"
)

// startInputReader converts arbitrary read boundaries into complete gestures.
// Closing a terminal screen cancels its reader without closing caller-owned stdin.
func startInputReader(r *os.File) (<-chan Event, func(), error) {
	ready, interrupt, err := inputWaiter(r)
	if err != nil {
		return nil, nil, err
	}
	chunks := make(chan []byte, 4)
	events := make(chan Event, 16)
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		defer close(chunks)
		for ready() {
			block := make([]byte, 4096)
			n, err := r.Read(block)
			if n > 0 {
				select {
				case chunks <- block[:n]:
				case <-done:
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	go decodeEvents(chunks, events, done)
	var once sync.Once
	return events, func() {
		once.Do(func() {
			close(done)
			interrupt(stopped)
		})
	}, nil
}

// Bracketed pastes can take many reads. Keep only a possible trailing marker
// prefix between chunks so an oversized or incomplete paste stays bounded.
func decodeEvents(chunks <-chan []byte, events chan<- Event, done <-chan struct{}) {
	defer close(events)
	var buf, paste []byte
	var esc <-chan time.Time
	for {
		select {
		case <-done:
			return
		case chunk, ok := <-chunks:
			if !ok {
				if paste == nil && len(buf) == 1 && buf[0] == 0x1b {
					emit(events, done, Event{Key: KeyEsc})
				}
				return
			}
			buf = append(buf, chunk...)
			esc = nil
		case <-esc:
			buf = nil
			esc = nil
			if !emit(events, done, Event{Key: KeyEsc}) {
				return
			}
		}
		for len(buf) > 0 {
			if paste == nil && bytes.HasPrefix(buf, []byte(pasteStart)) {
				paste = []byte{}
				buf = buf[len(pasteStart):]
			}
			if paste != nil {
				end := bytes.Index(buf, []byte(pasteEnd))
				n := end
				if end < 0 {
					n = len(buf) - len(pasteEnd) + 1
				}
				if n > 0 {
					take := min(n, maxPaste-len(paste))
					paste = append(paste, buf[:take]...)
					buf = buf[n:]
				}
				if end < 0 {
					break
				}
				buf = buf[len(pasteEnd):]
				if !emit(events, done, pasteEvent(paste)) {
					return
				}
				paste = nil
				continue
			}
			ev, n := ParseEvent(buf)
			if n == 0 {
				// Only a lone ESC has a timeout. A split paste opener, CSI
				// sequence or UTF-8 character must wait for its next byte.
				if len(buf) == 1 && buf[0] == 0x1b {
					esc = time.After(35 * time.Millisecond)
				}
				break
			}
			buf = buf[n:]
			if ev == (Event{}) || (ev.Kind == EventMouse && ev.Mouse == MouseOther) {
				continue
			}
			if !emit(events, done, ev) {
				return
			}
		}
	}
}

func emit(events chan<- Event, done <-chan struct{}, ev Event) bool {
	select {
	case events <- ev:
		return true
	case <-done:
		return false
	}
}
