package main

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/smarticen/rex-ade/internal/terminal"
)

// Reports use the terminal's normal scrollback. Files, pipes and dumb
// terminals retain the plain command formats, independently for each stream.
type console struct {
	out   io.Writer
	width int
	color bool
}

func tty(w io.Writer) *console {
	f, ok := w.(*os.File)
	if !ok || !terminal.IsInteractive(f) {
		return nil
	}
	cols, _, ok := terminal.TerminalSize(f.Fd())
	if !ok || cols <= 0 {
		cols = 80
	}
	return &console{out: w, width: min(cols, 116), color: terminal.ColorEnabled()}
}

func (c *console) ink(code, text string) string {
	return terminal.Style(c.color, code, terminal.Clean(text))
}

func (c *console) line(s string) {
	fmt.Fprintln(c.out, strings.TrimRight(s, " "))
}

func (c *console) heading(title, detail string) {
	c.pair(c.ink(terminal.Bold, title), c.ink(terminal.Muted, detail))
}

func (c *console) section(name string) {
	c.line("")
	c.heading(name, "")
}

// Wrap between pieces of metadata. Keep IDs and paths intact so they can
// still be copied from scrollback when the terminal wraps a long token.
func (c *console) pair(label string, values ...string) {
	line := label
	for _, value := range values {
		if value == "" {
			continue
		}
		if line != "" && terminal.Width(line)+2+terminal.Width(value) > c.width {
			c.line(line)
			line = ""
		}
		if line != "" {
			line += "  "
		} else if terminal.Width(value)+4 <= c.width {
			line = "    "
		}
		line += value
	}
	if line != "" {
		c.line(line)
	}
}

func (c *console) field(name, value string) {
	if value == "" {
		return
	}
	label := "  " + c.ink(terminal.Muted, name)
	value = c.ink(terminal.Text, value)
	if terminal.Width(value)+14 <= c.width {
		label = terminal.PadRight(label, 12)
	}
	c.pair(label, value)
}

func (c *console) memberField(name, value string) {
	if value != "" {
		c.pair("", c.ink(terminal.Muted, name), c.ink(terminal.Subtle, value))
	}
}

func (c *console) notice(code, label, detail string) {
	c.pair(c.ink(code, label), c.ink(terminal.Text, detail))
}

// Descriptions may wrap at words. Raw messages, paths and IDs use pair.
func (c *console) description(label, desc string, column int) {
	indent := "    "
	if c.width-column >= 22 && terminal.Width(label)+2 <= column {
		indent = strings.Repeat(" ", column)
		label = terminal.PadRight(label, column)
	} else {
		if terminal.Width(label) > c.width {
			label = strings.TrimLeft(label, " ")
		}
		c.line(label)
		label = indent
	}
	words := strings.Fields(terminal.Clean(desc))
	limit := max(1, c.width-len(indent))
	var line string
	for _, word := range words {
		if line != "" && terminal.Width(line)+1+terminal.Width(word) > limit {
			c.line(label + c.ink(terminal.Subtle, line))
			label, line = indent, ""
		}
		for terminal.Width(word) > limit {
			part := terminal.Clip(word, limit)
			if part == "" {
				break
			}
			if i := strings.LastIndexByte(part, '|'); i >= 0 {
				part = part[:i+1]
			}
			c.line(label + c.ink(terminal.Subtle, part))
			label, word = indent, word[len(part):]
		}
		if line != "" {
			line += " "
		}
		line += word
	}
	c.line(label + c.ink(terminal.Subtle, line))
}

func stateInk(value string) string {
	switch value {
	case "active", "idle", "done", "completed", "submitted", "resumed", "installed", "ready", "linked":
		return terminal.Good
	case "working", "pending", "queued", "cached", "unknown", "missing":
		return terminal.Warn
	case "blocked", "failed", "uncertain", "unavailable":
		return terminal.Bad
	default:
		return terminal.Subtle
	}
}

func warn(message string) {
	if c := tty(os.Stderr); c != nil {
		c.notice(terminal.Warn, "Notice", message)
		return
	}
	fmt.Fprintln(os.Stderr, message)
}
