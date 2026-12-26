package terminal

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCleanDisplayText(t *testing.T) {
	tests := []struct{ input, want string }{
		{"A\r\nB\tC\nD\rE\u2028F\u2029", "A B C D E F "},
		{"\x00\x01\x07\x7fabc\u202Edef\u2066ghi\u2069", "abcdefghi"},
		{"项目\x1b[2J\x1b[?25h\x1b[31m红\x1b[0m", "项目红"},
		{"ab\x1b]52;c;YQ==\x07cd", "abcd"},
		{"\x1b]8;;https://example.org\x1b\\link\x1b]8;;\x1b\\", "link"},
		{"a\u009b3;4H\u009dtitle\u009cb", "ab"},
		{"a\x1bPdiscard\x1b\\b", "ab"},
		{"a\x1b[3;", "a"},
		{"a\x1b]unterminated", "a"},
		{"a\x1b", "a"},
		{"\xff", "�"},
		{"👩🏽‍💻e\u0301", "👩🏽‍💻e\u0301"},
	}
	for _, tt := range tests {
		if got := Clean(tt.input); got != tt.want {
			t.Errorf("Clean(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
	if got := StripANSI(" \x1b[1m标题\x1b[0m\n\ttext"); got != " 标题\n\ttext" {
		t.Errorf("StripANSI changed whitespace: %q", got)
	}
}

func TestPlainTextReport(t *testing.T) {
	raw := "\x1b]7501;state=done:app=codex\x1b\\Done\r\nA\x1b]0;multi\nline\aB\n\x1b[1m检查\x1b[0m\u202E"
	if got := PlainText(raw); got != "Done\nAB\n检查" {
		t.Fatalf("unsafe report: %q", got)
	}
}

func TestGraphemeLayout(t *testing.T) {
	for s, want := range map[string]int{
		"": 0, "hello": 5, "项目": 4, "e\u0301": 1, "👩🏽‍💻": 2, "🇨🇳": 2,
		"👨‍👩‍👧‍👦": 2, "❤️": 2, Style(true, Bold+Accent, "中a"): 3,
	} {
		if got := Width(s); got != want {
			t.Errorf("Width(%q) = %d, want %d", s, got, want)
		}
	}
	for _, cluster := range []string{"", "x", "调", "🇨🇳", "👩🏽‍💻", "e\u0301", "❤️", "👨‍👩‍👧‍👦"} {
		if cluster == "" {
			if Backspace("") != "" || DeleteFirst("") != "" {
				t.Fatal("editing empty input produced text")
			}
			continue
		}
		if Backspace("A"+cluster) != "A" || DeleteFirst(cluster+"B") != "B" {
			t.Errorf("editing split %q", cluster)
		}
		if Clip(cluster+"x", Width(cluster)) != cluster || Clip(cluster, Width(cluster)-1) != "" {
			t.Errorf("clipping split %q", cluster)
		}
	}
	s := Style(true, Accent+Bold, "A👩🏽‍💻中!")
	if got := Truncate(s, 4); got != Style(true, Accent+Bold, "A👩🏽‍💻")+"…" {
		t.Errorf("bad clipping or unfinished style %q", got)
	}
	if PadRight(s, 8) != s+"  " || Truncate(s, 6) != s || Truncate(s, 1) != "…" {
		t.Fatal("padding or truncation broke cell boundaries")
	}
	if Tail(s, 4) != "…中!" || Tail(s, 1) != "…" || Tail("A", 2) != "A" {
		t.Fatal("tail should keep the largest plain suffix that fits")
	}
}

func TestStyles(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("NO_COLOR", "")
	if !ColorEnabled() || Style(true, Bold+Accent, "x") != Bold+Accent+"x"+Reset {
		t.Fatal("missing composite style")
	}
	t.Setenv("NO_COLOR", "1")
	if ColorEnabled() || Style(ColorEnabled(), Good, "x") != "x" {
		t.Fatal("NO_COLOR was ignored")
	}
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "dumb")
	if ColorEnabled() {
		t.Fatal("dumb terminal must use plain text")
	}
}

func FuzzTextBounds(f *testing.F) {
	for _, s := range []string{"", "中a👩🏽‍💻b", "e\u0301", "\x1b[31m\nfoo\x1b[0m", "\xff\x00\x1b]"} {
		f.Add(s, uint8(4))
	}
	f.Fuzz(func(t *testing.T, s string, limit uint8) {
		clean := Clean(s)
		if !utf8.ValidString(clean) || strings.ContainsAny(clean, "\r\n\t\x1b") || Clean(clean) != clean {
			t.Fatalf("unsafe or unstable cleaned text %q", clean)
		}
		width := int(limit)
		styled := Style(true, Accent, clean)
		for _, got := range []string{Clip(styled, width), Truncate(styled, width), Tail(styled, width)} {
			if !utf8.ValidString(got) || Width(got) > width {
				t.Fatalf("%q exceeded %d cells", got, width)
			}
		}
	})
}

func TestMatchSpanKeepsWholeGraphemes(t *testing.T) {
	for _, tc := range []struct{ line, query, want string }{
		{"编译 Search", "sea", "Sea"},
		{"İstanbul · API", "Api", "API"},
		{"部署 👩🏽‍💻 进度", "💻", "👩🏽‍💻"},
		{"Café • 1", "fe", "fé"},
		{"no results", "foo", ""},
		{"unchanged", "", ""},
	} {
		left, matched, right := MatchSpan(tc.line, tc.query)
		if matched != tc.want || tc.line != left+matched+right {
			t.Errorf("%q %q: got %q %q %q", tc.line, tc.query, left, matched, right)
		}
	}
}
