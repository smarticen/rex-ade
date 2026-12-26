package terminal

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
)

const (
	enterScreen = "\x1b[?1049h\x1b[?25l\x1b[?1000h\x1b[?1006h\x1b[?2004h"
	leaveScreen = "\x1b[?2004l\x1b[?1006l\x1b[?1000l\x1b[0m\x1b[?25h\x1b[?1049l"
)

// Screen owns terminal modes and event readers, never the caller's files.
// Close restores the terminal even after an interrupted or failed draw.
type Screen struct {
	Events    <-chan Event
	out       *os.File
	paint     painter
	once      sync.Once
	release   func()
	alternate atomic.Bool
}

// IsInteractive distinguishes a cursor-addressable terminal from a TTY
// that can only display a plain text stream.
func IsInteractive(f *os.File) bool {
	return os.Getenv("TERM") != "dumb" && IsTerminal(f)
}

// Open enters the alternate screen and starts raw key, mouse and paste input.
// A closed Events channel denotes EOF or an external termination signal.
func Open(in, out *os.File) (*Screen, error) {
	if in == nil {
		in = os.Stdin
	}
	if out == nil {
		out = os.Stdout
	}
	if os.Getenv("TERM") == "dumb" {
		return nil, fmt.Errorf("interactive terminal required (TERM=dumb lacks cursor control)")
	}
	if !IsTerminal(in) || !IsTerminal(out) {
		return nil, fmt.Errorf("interactive terminal required")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	restoreIn, err := enableRawMode(in.Fd())
	if err != nil {
		stop()
		return nil, err
	}
	restoreOut, err := enableOutput(out)
	if err != nil {
		restoreIn()
		stop()
		return nil, err
	}
	restore := func() {
		_, _ = io.WriteString(out, leaveScreen)
		restoreOut()
		restoreIn()
		stop()
	}
	// Ask once, only while an interactive Rex terminal belongs to us.
	// An unsupported query must never hold up input or the first draw.
	auto := autoAppearance()
	enter := enterScreen
	if auto {
		enter += "\x1b[?996n"
	}
	if _, err := io.WriteString(out, enter); err != nil {
		restore()
		return nil, err
	}

	input, cancelInput, err := startInputReader(in)
	if err != nil {
		restore()
		return nil, err
	}
	resize, cancelResize := watchResize(out)
	events := make(chan Event)
	screen := &Screen{Events: events, out: out, paint: painter{out: out}}
	go func() {
		defer close(events)
		for {
			var ev Event
			select {
			case <-ctx.Done():
				return
			case _, ok := <-resize:
				if !ok {
					return
				}
				ev = Event{Kind: EventResize}
			case e, ok := <-input:
				if !ok {
					return
				}
				if e.Kind == reportDark || e.Kind == reportLight {
					if !auto {
						continue
					}
					auto = false
					if (e.Kind == reportLight) == light {
						continue
					}
					screen.alternate.Store(true)
					ev = Event{Kind: EventResize}
				} else {
					ev = e
				}
			}
			if !emit(events, ctx.Done(), ev) {
				return
			}
		}
	}()
	screen.release = func() {
		cancelResize()
		cancelInput()
		restore()
	}
	return screen, nil
}

func autoAppearance() bool {
	pref := strings.ToLower(os.Getenv("REX_ADE_THEME"))
	return os.Getenv("REX_BLOCK") != "" && ColorEnabled() && pref != "light" && pref != "dark"
}

var otherAppearance = sync.OnceValue(func() *strings.Replacer {
	return strings.NewReplacer(alternateTones...)
})

func (s *Screen) Close() { s.once.Do(s.release) }

func (s *Screen) Size() (int, int) {
	if w, h, ok := TerminalSize(s.out.Fd()); ok {
		return w, h
	}
	return 80, 24
}

func (s *Screen) Draw(frame string) error {
	w, h := s.Size()
	if s.alternate.Load() {
		frame = otherAppearance().Replace(frame)
	}
	return s.paint.draw(frame, w, h)
}

// painter writes changed rows in one pass, clearing old cells *before* text.
// Absolute positioning avoids both last-column erasure and bottom-row scrolling.
type painter struct {
	out           io.Writer
	width, height int
	lines         []string
}

func (p *painter) draw(frame string, width, height int) error {
	if width <= 0 || height <= 0 {
		return nil
	}
	lines := strings.Split(strings.TrimSuffix(frame, "\n"), "\n")
	if len(lines) > height {
		lines = lines[:height]
	}
	previous := p.lines
	var buf strings.Builder
	if width != p.width || height != p.height {
		buf.WriteString("\x1b[2J")
		previous = nil
	}
	for i := 0; i < len(lines) || i < len(previous); i++ {
		line := ""
		if i < len(lines) {
			if i < len(previous) && lines[i] == previous[i] {
				continue
			}
			line = Clip(filter(lines[i], styledLine), width)
			if last := strings.LastIndexByte(line, '\x1b'); last >= 0 && !strings.HasPrefix(line[last:], Reset) {
				line += Reset
			}
			lines[i] = line
		}
		if i < len(previous) && line == previous[i] {
			continue
		}
		fmt.Fprintf(&buf, "\x1b[%d;1H\x1b[2K%s", i+1, line)
	}
	if buf.Len() == 0 {
		return nil
	}
	n, err := io.WriteString(p.out, buf.String())
	if n != buf.Len() && err == nil {
		err = io.ErrShortWrite
	}
	if err != nil {
		// An output error can leave a partially written frame.
		p.width, p.height = 0, 0
		return err
	}
	p.width, p.height, p.lines = width, height, lines
	return nil
}
