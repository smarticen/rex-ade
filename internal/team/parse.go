package team

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

func Load(path string) (*Team, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(string(raw))
}

// Parse decodes supported team.md fields. Extensions remain in the source
// document so updating a single member cannot erase unrelated settings.
func Parse(content string) (*Team, error) {
	d, err := parseDocument(content)
	if err != nil {
		return nil, err
	}
	t := &Team{Version: 1, Layout: LayoutConfig{Mode: "sidebar", MaxPanes: 3}, Members: map[string]Member{}, Body: d.body, source: d}
	if err := uniqueKeys(d.fields); err != nil {
		return nil, err
	}
	for _, item := range d.fields {
		switch item.key {
		case "version":
			t.Version, err = item.integer()
		case "lead":
			t.Lead = strings.TrimPrefix(unquoteYAML(item.value), "@")
		case "layout":
			err = t.Layout.decode(item.children)
		case "members":
			err = t.decodeMembers(item.children)
		case "workflow":
			err = t.decodeWorkflow(item.children)
		}
		if err != nil {
			return nil, err
		}
	}
	d.baseline = t.fields()
	return t, nil
}

func uniqueKeys(items []*field) error {
	seen := map[string]bool{}
	for _, item := range items {
		if seen[item.key] {
			return fmt.Errorf("line %d: duplicate key %q", item.line, item.key)
		}
		seen[item.key] = true
	}
	return nil
}

func (f *field) integer() (int, error) {
	n, err := strconv.Atoi(unquoteYAML(f.value))
	if err != nil {
		return 0, fmt.Errorf("line %d: invalid integer for %s", f.line, f.key)
	}
	return n, nil
}

func (f *field) boolean() (bool, error) {
	b, err := strconv.ParseBool(unquoteYAML(f.value))
	if err != nil {
		return false, fmt.Errorf("line %d: invalid bool for %s", f.line, f.key)
	}
	return b, nil
}

func (l *LayoutConfig) decode(items []*field) error {
	if err := uniqueKeys(items); err != nil {
		return err
	}
	for _, item := range items {
		var err error
		switch item.key {
		case "mode":
			l.Mode = unquoteYAML(item.value)
		case "max_panes":
			l.MaxPanes, err = item.integer()
			if err == nil && l.MaxPanes < 1 {
				return fmt.Errorf("line %d: max_panes must be a positive integer", item.line)
			}
		case "default_worktree":
			l.DefaultWorktree, err = item.boolean()
		case "board":
			var board bool
			board, err = item.boolean()
			l.Board = &board
		case "board_ratio":
			l.BoardRatio, err = item.integer()
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (t *Team) decodeMembers(items []*field) error {
	for _, item := range items {
		name := strings.TrimPrefix(item.key, "@")
		if _, duplicate := t.Members[name]; duplicate {
			return fmt.Errorf("line %d: duplicate member %q", item.line, name)
		}
		if err := uniqueKeys(item.children); err != nil {
			return err
		}
		item.key = name
		m := Member{Name: name, Permission: "full", Lifecycle: "ephemeral", Worktree: "inherit"}
		for _, f := range item.children {
			v := unquoteYAML(f.value)
			switch f.key {
			case "harness":
				m.Harness = v
			case "model":
				m.Model = v
			case "reasoning":
				m.Reasoning = v
			case "permission":
				m.Permission = v
			case "lifecycle":
				m.Lifecycle = v
			case "worktree":
				m.Worktree = v
			case "repo":
				m.Repo = v
			case "readonly":
				b, err := f.boolean()
				if err != nil {
					return err
				}
				m.Readonly = b
			case "role":
				m.Role = v
			}
		}
		t.Members[name] = m
	}
	return nil
}
