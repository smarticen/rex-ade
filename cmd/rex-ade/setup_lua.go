package main

import (
	"fmt"
	"regexp"
	"strings"
)

// Only inspect lexical tokens. Never execute user configuration during setup.
// Match a long bracket opener before consuming a whole line as a comment.
var luaToken = regexp.MustCompile(`(?s)^(?:--\[=*\[|--|\[=*\[|"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|[A-Za-z_][A-Za-z0-9_]*|.)`)

// pluginInsertion returns -1 for an existing require, otherwise the byte
// before the top-level return (or EOF). Nested returns belong to their blocks.
func pluginInsertion(content string) (int, error) {
	insert, depth := len(content), 0
	require := false
	rest := content
	for {
		rest = strings.TrimLeft(rest, " \t\r\n\v\f")
		if rest == "" {
			return insert, nil
		}
		offset := len(content) - len(rest)
		token := luaToken.FindString(rest)
		rest = rest[len(token):]
		var literal string
		switch {
		case token == "--":
			_, rest, _ = strings.Cut(rest, "\n")
			continue
		case strings.HasSuffix(token, "[") && len(token) > 1:
			opener := strings.TrimPrefix(token, "--")
			close := "]" + opener[1:len(opener)-1] + "]"
			var ok bool
			literal, rest, ok = strings.Cut(rest, close)
			if !ok {
				return 0, fmt.Errorf("unterminated Lua long bracket")
			}
			if token != opener {
				continue
			}
		case token[0] == '"' || token[0] == '\'':
			if len(token) < 2 {
				return 0, fmt.Errorf("unterminated Lua string")
			}
			literal = token[1 : len(token)-1]
		}
		if require && literal == "plugins.rex-ade" {
			return -1, nil
		}
		// Includes the common pcall(require, "module") idiom.
		require = token == "require" || require && (token == "(" || token == ",")
		switch token {
		case "function", "if", "do", "repeat":
			depth++
		case "end", "until":
			depth--
		case "return":
			if depth == 0 && insert == len(content) {
				insert = offset
				start := strings.LastIndexByte(content[:offset], '\n') + 1
				if strings.TrimSpace(content[start:offset]) == "" {
					insert = start
				}
			}
		}
	}
}
