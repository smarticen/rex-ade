// Package terminal provides cell-aware text, terminal input and incremental
// screen updates shared by the workflow board and task manager.
package terminal

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rivo/uniseg"
)

// Clean turns untrusted names, messages and paths into a single display line.
// Keep grapheme joiners (including emoji), but strip terminal commands and
// text-direction overrides that could move a label away from its hit target.
func Clean(s string) string { return filter(s, plainLine) }

// PlainText preserves line breaks in reports while discarding terminal commands,
// control characters and directional overrides, including multi-line OSC data.
func PlainText(s string) string {
	lines := strings.Split(strings.ReplaceAll(StripANSI(s), "\r\n", "\n"), "\n")
	for i, line := range lines {
		lines[i] = Clean(line)
	}
	return strings.Join(lines, "\n")
}

// StripANSI removes control sequences without altering printable text or
// explicit line breaks. It also handles OSC hyperlinks and clipboard commands.
func StripANSI(s string) string {
	return filter(s, removeEscapes)
}

type textMode int

const (
	removeEscapes textMode = iota
	plainLine
	styledLine
)

// Copy only when something has to change. In particular, the final pass over
// a styled frame permits SGR colors but never cursor, mode or clipboard writes.
func filter(s string, mode textMode) string {
	var b strings.Builder
	start := 0
	for i := 0; i < len(s); {
		if s[i] >= ' ' && s[i] < 0x7f {
			i++
			continue
		}
		r, n := utf8.DecodeRuneInString(s[i:])
		replacement := ""
		if size := escapeSize(s[i:], r, n); size > 0 {
			if mode == styledLine && isSGR(s[i:i+size]) {
				i += size
				continue
			}
			n = size
		} else if mode == removeEscapes {
			i += n
			continue
		} else {
			switch {
			case r == '\r', r == '\n', r == '\t', r == '\u2028', r == '\u2029':
				replacement = " "
				if r == '\r' && i+1 < len(s) && s[i+1] == '\n' {
					n++
				}
			case r == utf8.RuneError && n == 1:
				replacement = "�"
			case !unicode.IsControl(r) && !unicode.Is(unicode.Bidi_Control, r):
				i += n
				continue
			}
		}
		b.WriteString(s[start:i])
		b.WriteString(replacement)
		i += n
		start = i
	}
	if start == 0 {
		return s
	}
	b.WriteString(s[start:])
	return b.String()
}

func isSGR(seq string) bool {
	if !strings.HasPrefix(seq, "\x1b[") || seq[len(seq)-1] != 'm' {
		return false
	}
	for _, c := range seq[2 : len(seq)-1] {
		if (c < '0' || c > '9') && c != ';' && c != ':' {
			return false
		}
	}
	return true
}

// escapeSize recognizes both 7-bit ESC and UTF-8 C1 encodings. Truncated
// sequences are discarded all the way to the end of the string.
func escapeSize(s string, r rune, n int) int {
	switch r {
	case '\x1b':
		if len(s) == 1 {
			return 1
		}
		switch s[1] {
		case '[', ']', 'P', 'X', '^', '_':
			r = rune(s[1]) + 0x40
			n++
		default:
			for n < len(s) && s[n] >= 0x20 && s[n] <= 0x2f {
				n++
			}
			if n < len(s) && s[n] >= 0x30 && s[n] <= 0x7e {
				n++
			}
			return n
		}
	case '\u0090', '\u0098', '\u009b', '\u009d', '\u009e', '\u009f':
	case '\u009c':
		return n
	default:
		return 0
	}
	if r == '\u009b' {
		for n < len(s) {
			v := s[n]
			n++
			if v >= 0x40 && v <= 0x7e {
				break
			}
		}
		return n
	}
	for n < len(s) {
		if s[n] == '\a' {
			return n + 1
		}
		if strings.HasPrefix(s[n:], "\x1b\\") || strings.HasPrefix(s[n:], "\u009c") {
			return n + 2
		}
		n++
	}
	return n
}

// Width reports the number of terminal cells occupied by one styled line.
func Width(s string) int { return uniseg.StringWidth(StripANSI(s)) }

// Truncate preserves whole grapheme clusters and reserves one cell for an
// ellipsis when content is omitted. Use Clean before styling external text.
func Truncate(s string, cols int) string {
	if cols <= 0 {
		return ""
	}
	if Width(s) <= cols {
		return s
	}
	return Clip(s, cols-1) + "…"
}

// Clip is the non-ellipsizing variant for fixed-size panels. It takes trusted
// styled text and resets the style when a span has to be cut.
func Clip(s string, cols int) string {
	if cols <= 0 {
		return ""
	}
	plain := StripANSI(s)
	rest := plain
	state := -1
	for len(rest) > 0 {
		_, next, w, st := uniseg.FirstGraphemeClusterInString(rest, state)
		if w > cols {
			break
		}
		rest, state, cols = next, st, cols-w
	}
	if rest == "" {
		return s
	}
	keep := len(plain) - len(rest)
	if keep == 0 {
		return ""
	}
	if len(plain) == len(s) {
		return s[:keep]
	}
	// Position ANSI escapes in the original string by counting only the
	// bytes belonging to visible graphemes.
	i := 0
	for i < len(s) && keep > 0 {
		r, n := utf8.DecodeRuneInString(s[i:])
		if size := escapeSize(s[i:], r, n); size > 0 {
			i += size
		} else {
			i += n
			keep -= n
		}
	}
	return s[:i] + Reset
}

func PadRight(s string, cols int) string {
	if n := cols - Width(s); n > 0 {
		return s + strings.Repeat(" ", n)
	}
	return s
}

// Tail keeps the end of plain text visible, for paths and text input.
func Tail(s string, cols int) string {
	if cols <= 0 {
		return ""
	}
	s = StripANSI(s)
	w := uniseg.StringWidth(s)
	if w <= cols {
		return s
	}
	state := -1
	for w >= cols && s != "" {
		_, next, n, st := uniseg.FirstGraphemeClusterInString(s, state)
		s, w, state = next, w-n, st
	}
	return "…" + s
}

// Backspace and DeleteFirst remove one grapheme, not one UTF-8 byte or rune.
func Backspace(s string) string {
	rest := s
	state := -1
	for rest != "" {
		_, next, _, st := uniseg.FirstGraphemeClusterInString(rest, state)
		if next == "" {
			break
		}
		rest, state = next, st
	}
	return s[:len(s)-len(rest)]
}

func DeleteFirst(s string) string {
	_, rest, _, _ := uniseg.FirstGraphemeClusterInString(s, -1)
	return rest
}

// MatchSpan returns the first case-insensitive match expanded to whole
// graphemes. A case mapping can change byte length, and applying a style
// inside an emoji or combining sequence can change its terminal width.
func MatchSpan(line, query string) (before, match, after string) {
	if query == "" {
		return line, "", ""
	}
	q := strings.ToLower(query)
	at := strings.Index(strings.ToLower(line), q)
	if at < 0 {
		return line, "", ""
	}
	start, pos := 0, 0
	clusters := uniseg.NewGraphemes(line)
	for clusters.Next() {
		first, last := clusters.Positions()
		if pos <= at {
			start = first
		}
		pos += len(strings.ToLower(clusters.Str()))
		if pos >= at+len(q) {
			return line[:start], line[start:last], line[last:]
		}
	}
	return line, "", ""
}
