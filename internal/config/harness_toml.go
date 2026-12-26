package config

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ParseHarnessesTOML reads the harnesses.toml subset of string, string-array
// and boolean properties. Other top-level tables are left alone.
func ParseHarnessesTOML(content string) (map[string]Harness, error) {
	reg := make(map[string]Harness)
	if err := parseHarnesses(content, reg); err != nil {
		return nil, err
	}
	return reg, nil
}

func parseHarnesses(content string, reg map[string]Harness) error {
	if !utf8.ValidString(content) || strings.ContainsRune(content, 0) {
		return fmt.Errorf("expected UTF-8 text without NUL bytes")
	}
	lines := strings.Split(strings.TrimPrefix(content, "\ufeff"), "\n")
	seen := make(map[string]map[string]bool)
	var name string
	for i := 0; i < len(lines); i++ {
		n := i + 1
		line := configLine(lines[i])
		if line == "" {
			continue
		}
		if line[0] == '[' {
			if !strings.HasSuffix(line, "]") {
				return fmt.Errorf("line %d: incomplete section", n)
			}
			table := strings.TrimSpace(line[1 : len(line)-1])
			name = ""
			if !strings.HasPrefix(table, "harnesses.") {
				continue
			}
			name = strings.TrimSpace(strings.TrimPrefix(table, "harnesses."))
			if name == "" || strings.IndexFunc(name, unicode.IsSpace) >= 0 || strings.ContainsAny(name, "[]") {
				return fmt.Errorf("line %d: invalid harness name %q", n, name)
			}
			if seen[name] != nil {
				return fmt.Errorf("line %d: duplicate harness %q", n, name)
			}
			seen[name] = make(map[string]bool)
			if _, exists := reg[name]; !exists {
				reg[name] = Harness{Name: name}
			}
			continue
		}
		if name == "" {
			continue
		}
		key, raw, ok := strings.Cut(line, "=")
		key, raw = strings.TrimSpace(key), strings.TrimSpace(raw)
		if !ok || key == "" || raw == "" {
			return fmt.Errorf("line %d: expected key = value", n)
		}
		if seen[name][key] {
			return fmt.Errorf("line %d: duplicate key %q in harness %q", n, key, name)
		}
		seen[name][key] = true
		if strings.HasPrefix(raw, "[") && !strings.HasSuffix(raw, "]") {
			var array strings.Builder
			array.WriteString(raw)
			for i+1 < len(lines) {
				i++
				part := configLine(lines[i])
				array.WriteByte(' ')
				array.WriteString(part)
				if strings.HasSuffix(part, "]") {
					break
				}
			}
			raw = array.String()
		}
		h := reg[name]
		if err := h.setOption(key, raw); err != nil {
			return fmt.Errorf("line %d: %s.%s: %w", n, name, key, err)
		}
		reg[name] = h
	}
	return nil
}

// Delimiters inside quotes are data. Only double-quoted TOML strings
// interpret escapes, so a literal path may end in a backslash.
func splitOutsideQuotes(s string, delim byte) (string, string) {
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote == '"' && c == '\\':
			i++
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == delim:
			return s[:i], s[i+1:]
		}
	}
	return s, ""
}

func configLine(line string) string {
	s, _ := splitOutsideQuotes(line, '#')
	return strings.TrimSpace(s)
}

func configString(s string) (string, error) {
	if s == "" {
		return "", fmt.Errorf("missing value")
	}
	switch s[0] {
	case '"':
		v, err := strconv.Unquote(s)
		if err != nil || !utf8.ValidString(v) || strings.ContainsRune(v, 0) {
			return "", fmt.Errorf("invalid quoted string")
		}
		return v, nil
	case '\'':
		if len(s) < 2 || s[len(s)-1] != '\'' || strings.ContainsRune(s[1:len(s)-1], '\'') {
			return "", fmt.Errorf("invalid literal string")
		}
		return s[1 : len(s)-1], nil
	case '[':
		return "", fmt.Errorf("expected a string")
	default:
		// Retain the original parser's support for unquoted values.
		return s, nil
	}
}

func configArray(s string) ([]string, error) {
	if len(s) < 2 || s[0] != '[' || s[len(s)-1] != ']' {
		return nil, fmt.Errorf("expected an array of strings")
	}
	var out []string
	for rest := strings.TrimSpace(s[1 : len(s)-1]); rest != ""; {
		part, next := splitOutsideQuotes(rest, ',')
		v, err := configString(strings.TrimSpace(part))
		if err != nil {
			return nil, err
		}
		out = append(out, v)
		rest = strings.TrimSpace(next)
	}
	return out, nil
}

func (h *Harness) setOption(key, raw string) error {
	if key == "aliases" || key == "extra_args" {
		values, err := configArray(raw)
		if key == "aliases" {
			h.Aliases = values
		} else {
			h.ExtraArgs = values
		}
		return err
	}
	v, err := configString(raw)
	if err != nil {
		return err
	}
	switch key {
	case "display_name":
		h.DisplayName = v
	case "bin":
		h.Bin = v
	case "model_flag":
		h.ModelFlag = v
	case "reasoning_flag":
		h.ReasoningFlag = v
	case "context_flag":
		h.ContextFlag = v
	case "context_file_flag":
		h.ContextFileFlag = v
	case "session_id_flag":
		h.SessionIDFlag = v
	case "resume_flag":
		h.ResumeFlag = v
	case "resume_cmd_template":
		h.ResumeCmdTemplate = v
	case "steer":
		b, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("invalid boolean %q", v)
		}
		h.Steer = new(b)
	case "permission_readonly", "permission_auto", "permission_full":
		if h.PermissionFlags == nil {
			h.PermissionFlags = make(map[string]string)
		}
		h.PermissionFlags[strings.TrimPrefix(key, "permission_")] = v
	case "cmd_template":
		h.CmdTemplate = v
	case "default_model":
		h.DefaultModel = v
	case "default_reasoning":
		h.DefaultReason = v
	case "default_permission":
		h.DefaultPerm = harnessKey(v)
		if !validPermission(h.DefaultPerm) {
			return fmt.Errorf("unknown permission %q", v)
		}
	case "install_hint":
		h.InstallHint = v
	default:
		return fmt.Errorf("unknown harness option")
	}
	return nil
}
