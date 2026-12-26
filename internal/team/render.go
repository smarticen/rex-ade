package team

import (
	"reflect"
	"strconv"
	"strings"
	"unicode"
)

// Render preserves unedited frontmatter, extensions and Markdown byte-for-byte.
// New teams use a stable lead-first order; rendering never changes the model.
func (t *Team) Render() string {
	var out strings.Builder
	current := t.fields()
	if t.source == nil {
		out.WriteString("---\n")
		writeFields(&out, current, 0, "\n")
		out.WriteString("---\n\n")
		out.WriteString(t.Body)
		return out.String()
	}
	d := t.source
	out.WriteString(d.open)
	d.merge(&out, d.fields, d.baseline, current, 0)
	out.WriteString(d.trailing)
	out.WriteString(d.close)
	if t.Body == d.body {
		out.WriteString(d.rawBody)
	} else if t.Body != "" {
		if !strings.HasSuffix(d.close, "\n") {
			out.WriteString(d.eol)
		}
		out.WriteString(d.eol)
		out.WriteString(strings.ReplaceAll(strings.ReplaceAll(t.Body, "\r\n", "\n"), "\n", d.eol))
	}
	return out.String()
}

func scalar(s string) string {
	if s == "" || strings.TrimSpace(s) != s || strings.ContainsAny(s, "#:'\"\\[]{}") ||
		strings.ContainsRune("-?!&*@|>%,", rune(s[0])) || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return strconv.Quote(s)
	}
	return s
}

func value(key, s string) *field { return &field{key: key, value: s} }

func (t *Team) fields() []*field {
	version, mode, maxPanes := t.Version, t.Layout.Mode, t.Layout.MaxPanes
	if version <= 0 {
		version = 1
	}
	if mode == "" {
		mode = "sidebar"
	}
	if maxPanes <= 0 {
		maxPanes = 3
	}
	layout := &field{key: "layout", children: []*field{
		value("mode", scalar(mode)),
		value("max_panes", strconv.Itoa(maxPanes)),
		value("default_worktree", strconv.FormatBool(t.Layout.DefaultWorktree)),
	}}
	if t.Layout.Board != nil {
		layout.children = append(layout.children, value("board", strconv.FormatBool(*t.Layout.Board)))
	}
	if t.Layout.BoardRatio != 0 {
		layout.children = append(layout.children, value("board_ratio", strconv.Itoa(t.Layout.BoardRatio)))
	}
	members := &field{key: "members"}
	if lead, ok := t.Members[t.Lead]; ok {
		members.children = append(members.children, &field{key: t.Lead, children: lead.fields()})
	}
	for _, name := range t.memberNames() {
		if name == t.Lead {
			continue
		}
		members.children = append(members.children, &field{key: name, children: t.Members[name].fields()})
	}
	fields := []*field{value("version", strconv.Itoa(version)), layout, value("lead", scalar(t.Lead)), members}
	if len(t.Workflow) > 0 {
		steps := &field{key: "workflow"}
		for _, step := range t.Workflow {
			steps.children = append(steps.children, value("-", strconv.Quote(step.Format())))
		}
		fields = append(fields, steps)
	}
	return fields
}

func (m Member) fields() []*field {
	fields := []*field{value("harness", scalar(m.Harness))}
	add := func(key, s string) {
		if s != "" {
			fields = append(fields, value(key, scalar(s)))
		}
	}
	add("model", m.Model)
	add("reasoning", m.Reasoning)
	add("permission", m.Permission)
	if m.Lifecycle == "" {
		m.Lifecycle = "ephemeral"
	}
	add("lifecycle", m.Lifecycle)
	add("worktree", m.Worktree)
	add("repo", m.Repo)
	if m.Readonly {
		add("readonly", "true")
	}
	add("role", m.Role)
	return fields
}

func writeFields(out *strings.Builder, items []*field, indent int, eol string) {
	for _, item := range items {
		out.WriteString(strings.Repeat(" ", indent))
		if item.key == "-" {
			out.WriteString("-")
		} else {
			out.WriteString(scalar(item.key) + ":")
		}
		if item.value != "" {
			out.WriteString(" " + item.value)
		}
		out.WriteString(eol)
		writeFields(out, item.children, indent+2, eol)
	}
}

func byKey(fields []*field) map[string]*field {
	out := make(map[string]*field, len(fields))
	for _, f := range fields {
		out[f.key] = f
	}
	return out
}

// Reconcile only changed keys. Comparing normalized fields instead of raw text
// keeps absent defaults absent, and leaves hand-written key order untouched.
func (d *document) merge(out *strings.Builder, source, before, after []*field, indent int) {
	old, current, existing := byKey(before), byKey(after), byKey(source)
	if len(source) > 0 {
		indent = source[0].indent
	}
	for _, f := range source {
		prev, next := old[f.key], current[f.key]
		switch {
		case reflect.DeepEqual(prev, next):
			f.copy(out, false)
		case next == nil:
			f.copy(out, true)
		default:
			out.WriteString(f.prefix)
			header := f.raw
			if prev == nil || prev.value != next.value || f.value == "{}" || f.value == "[]" {
				header = f.replaceValue(next.value)
			}
			out.WriteString(header)
			var children []*field
			if prev != nil {
				children = prev.children
			}
			if indent == 0 && f.key == "workflow" {
				d.mergeWorkflow(out, f.children, children, next.children)
			} else {
				d.merge(out, f.children, children, next.children, indent+2)
			}
		}
	}
	for _, f := range after {
		if existing[f.key] == nil && !reflect.DeepEqual(old[f.key], f) {
			writeFields(out, []*field{f}, indent, d.eol)
		}
	}
}

// Keep a retained workflow step's original arrow or structured notation when
// a member is removed. Repeated identical steps are consumed in source order.
func (d *document) mergeWorkflow(out *strings.Builder, source, before, after []*field) {
	remaining := map[string][]*field{}
	indent := 2
	for i, f := range before {
		remaining[f.value] = append(remaining[f.value], source[i])
		indent = source[i].indent
	}
	written := map[*field]bool{}
	for _, f := range after {
		if matches := remaining[f.value]; len(matches) > 0 {
			matches[0].copy(out, false)
			written[matches[0]] = true
			remaining[f.value] = matches[1:]
		} else {
			writeFields(out, []*field{f}, indent, d.eol)
		}
	}
	for _, f := range source {
		if !written[f] {
			f.copy(out, true)
		}
	}
}

func (f *field) copy(out *strings.Builder, commentsOnly bool) {
	out.WriteString(f.prefix)
	if !commentsOnly {
		out.WriteString(f.raw)
	} else if code := stripYAMLComment(f.raw); len(code) < len(f.raw) {
		out.WriteString(strings.Repeat(" ", f.indent) + f.raw[len(code):])
	}
	for _, child := range f.children {
		child.copy(out, commentsOnly)
	}
}

func (f *field) replaceValue(value string) string {
	code := strings.TrimRight(stripYAMLComment(f.raw), " \t\r\n")
	if f.value != "" && value != "" {
		return strings.TrimSuffix(code, f.value) + value + f.raw[len(code):]
	}
	key, _, _ := strings.Cut(code, ":")
	if value != "" {
		value = " " + value
	}
	return key + ":" + value + f.raw[len(code):]
}
