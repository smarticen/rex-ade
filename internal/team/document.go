package team

import (
	"fmt"
	"strconv"
	"strings"
)

// A document holds the original lines and a normalized baseline. The typed
// config can change independently; rendering touches only changed fields.
type document struct {
	open, close, eol        string
	trailing, body, rawBody string
	fields, baseline        []*field
}

// field is one mapping key or workflow item in the supported frontmatter
// subset. Raw lines retain indentation, quoting, comments and line endings.
type field struct {
	key, value   string
	children     []*field
	raw, prefix  string
	line, indent int
}

func firstLine(content string) (line, rest string) {
	if i := strings.IndexByte(content, '\n'); i >= 0 {
		return content[:i+1], content[i+1:]
	}
	return content, ""
}

func parseDocument(content string) (*document, error) {
	first, rest := firstLine(content)
	if strings.TrimSpace(strings.TrimPrefix(first, "\ufeff")) != "---" {
		return nil, fmt.Errorf("team.md must start with YAML frontmatter delimited by ---")
	}
	d := &document{open: first, eol: "\n"}
	if strings.HasSuffix(d.open, "\r\n") {
		d.eol = "\r\n"
	}
	root := &field{indent: -1}
	stack := []*field{root}
	var comments strings.Builder
	for line := 2; rest != ""; line++ {
		var raw string
		raw, rest = firstLine(rest)
		if strings.TrimRight(raw, " \t\r\n") == "---" {
			d.fields = root.children
			d.trailing = comments.String()
			d.close = raw
			d.rawBody = rest
			d.body = strings.TrimPrefix(strings.ReplaceAll(d.rawBody, "\r\n", "\n"), "\n")
			return d, nil
		}
		clean := stripYAMLComment(raw)
		text := strings.TrimSpace(clean)
		if text == "" {
			comments.WriteString(raw)
			continue
		}
		indent := len(clean) - len(strings.TrimLeft(clean, " "))
		if clean[indent] == '\t' {
			return nil, fmt.Errorf("line %d: use spaces for indentation", line)
		}
		node := &field{prefix: comments.String(), raw: raw, line: line, indent: indent}
		comments.Reset()
		if strings.HasPrefix(text, "- ") || text == "-" {
			node.key = "-"
			node.value = strings.TrimSpace(text[1:])
		} else {
			key, value, ok := strings.Cut(text, ":")
			if !ok || strings.TrimSpace(key) == "" {
				return nil, fmt.Errorf("line %d: expected 'key: value' in frontmatter", line)
			}
			node.key, node.value = unquoteYAML(key), strings.TrimSpace(value)
		}
		for stack[len(stack)-1].indent >= indent {
			stack = stack[:len(stack)-1]
		}
		parent := stack[len(stack)-1]
		if n := len(parent.children); n > 0 && parent.children[0].indent != indent {
			return nil, fmt.Errorf("line %d: inconsistent indentation", node.line)
		}
		parent.children = append(parent.children, node)
		stack = append(stack, node)
	}
	return nil, fmt.Errorf("unterminated YAML frontmatter (missing closing ---)")
}

func stripYAMLComment(line string) string {
	var quote byte
	for i := 0; i < len(line); i++ {
		c := line[i]
		if quote != 0 {
			switch {
			case quote == '"' && c == '\\':
				i++
			case quote == '\'' && c == '\'' && i+1 < len(line) && line[i+1] == '\'':
				i++
			case c == quote:
				quote = 0
			}
			continue
		}
		boundary := i == 0 || line[i-1] == ' ' || line[i-1] == '\t'
		if (c == '"' || c == '\'') && (boundary || line[i-1] == ':') {
			quote = c
		} else if c == '#' && boundary {
			return line[:i]
		}
	}
	return line
}

func unquoteYAML(s string) string {
	s = strings.TrimSpace(s)
	if len(s) < 2 || s[0] != s[len(s)-1] {
		return s
	}
	switch s[0] {
	case '"':
		if value, err := strconv.Unquote(s); err == nil {
			return value
		}
		return s[1 : len(s)-1] // legacy literal backslashes in quoted values
	case '\'':
		return strings.ReplaceAll(s[1:len(s)-1], "''", "'")
	}
	return s
}
