package terminal

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"
)

func TestDrawChangedRowsOnly(t *testing.T) {
	const (
		clear = "\x1b[2J"
		line1 = "\x1b[1;1H\x1b[2K"
		line2 = "\x1b[2;1H\x1b[2K"
	)
	var output strings.Builder
	p := painter{out: &output}
	draw := func(frame string, w, h int, want string) {
		t.Helper()
		output.Reset()
		if err := p.draw(frame, w, h); err != nil {
			t.Fatal(err)
		}
		if got := output.String(); got != want {
			t.Fatalf("draw(%q, %d, %d) wrote %q, want %q", frame, w, h, got, want)
		}
	}
	// A full last row must never be followed by a newline or clear-to-end.
	draw("A中!\n12345\nhidden", 4, 2, clear+line1+"A中!"+line2+"1234")
	draw("A中!\n1234x\n", 4, 2, "")
	draw("A中!\n中👩🏽‍💻", 4, 2, line2+"中👩🏽‍💻")
	draw("A中!\n", 4, 2, line2)
	draw("A中!", 4, 2, "")
	draw("A中!", 2, 1, clear+line1+"A")
	draw("ignored", 0, 0, "")
}

func TestDrawAllowsOnlySGRAndResetsUnclosedSpans(t *testing.T) {
	var output strings.Builder
	p := painter{out: &output}
	frame := "\x1b]52;c;YQ==\x07\x1b[40;9H\x1b[?2004l" + Bold + "a\tb\u202E"
	if err := p.draw(frame, 4, 1); err != nil {
		t.Fatal(err)
	}
	want := "\x1b[2J\x1b[1;1H\x1b[2K" + Bold + "a b" + Reset
	if got := output.String(); got != want {
		t.Errorf("unsafe or unfinished frame: %q", got)
	}
}

type shortWriter struct{}

func (shortWriter) Write(p []byte) (int, error) { return len(p) - 1, nil }

func TestDrawRetriesEntireScreenAfterWriteError(t *testing.T) {
	p := painter{out: io.Discard}
	if err := p.draw("abc", 3, 1); err != nil {
		t.Fatal(err)
	}
	p.out = shortWriter{}
	if err := p.draw("def", 3, 1); err != io.ErrShortWrite {
		t.Fatalf("expected short write, got %v", err)
	}
	var output bytes.Buffer
	p.out = &output
	if err := p.draw("abc", 3, 1); err != nil || !strings.HasPrefix(output.String(), "\x1b[2J") {
		t.Errorf("failed to restore full screen: %q (%v)", output.String(), err)
	}
}

func TestOpenRejectsRedirectedStreams(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	in, out, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	defer out.Close()
	if IsTerminal(nil) || IsTerminal(in) || IsTerminal(out) {
		t.Fatal("non-interactive stream treated as terminal")
	}
	if _, _, ok := TerminalSize(out.Fd()); ok {
		t.Fatal("pipe reported a terminal size")
	}
	if screen, err := Open(in, out); err == nil || screen != nil {
		t.Fatal("interactive screen opened on a pipe")
	}
	out.Close()
	if got, err := io.ReadAll(in); err != nil || len(got) > 0 {
		t.Fatalf("terminal modes leaked into pipeline: %q (%v)", got, err)
	}
}

func TestDumbTerminalHasNoInteractiveMode(t *testing.T) {
	t.Setenv("TERM", "dumb")
	if IsInteractive(os.Stdout) {
		t.Fatal("dumb terminal offered an interactive screen")
	}
	if screen, err := Open(nil, nil); err == nil || !strings.Contains(err.Error(), "TERM=dumb") || screen != nil {
		t.Fatalf("expected an explicit unsupported terminal error, got %v", err)
	}
}
