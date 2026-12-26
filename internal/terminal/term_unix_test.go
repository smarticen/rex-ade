//go:build !windows

package terminal

import (
	"io"
	"os"
	"testing"
)

func TestStopDoesNotConsumeNextPrompt(t *testing.T) {
	in, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	defer writer.Close()
	events, stop, err := startInputReader(in)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(writer, "a"); err != nil {
		t.Fatal(err)
	}
	if e := <-events; e.Rune != 'a' {
		t.Fatalf("unexpected event %+v", e)
	}
	stop()
	stop()
	if _, err := io.WriteString(writer, "b"); err != nil {
		t.Fatal(err)
	}
	writer.Close()
	var b [1]byte
	if _, err := io.ReadFull(in, b[:]); err != nil || b[0] != 'b' {
		t.Fatalf("terminal reader consumed input after stop, got %q (%v)", b, err)
	}
}
