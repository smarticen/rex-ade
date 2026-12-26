package team

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// WorkflowStep describes a standardized collaboration route between user/members in team.md.
type WorkflowStep struct {
	From          string // "user" | member name
	To            string // "user" | "all" | member name
	Bidirectional bool   // true for <->, false for ->
	Label         string // optional concise collaboration description
}

// Format renders a WorkflowStep in canonical arrow syntax.
func (w WorkflowStep) Format() string {
	arrow := " -> "
	if w.Bidirectional {
		arrow = " <-> "
	}
	out := w.From + arrow + w.To
	if w.Label != "" {
		out += ": " + w.Label
	}
	return out
}

func normalizeEndpoint(raw string) string {
	s := strings.TrimPrefix(strings.TrimSpace(raw), "@")
	if strings.EqualFold(s, "user") {
		return "user"
	}
	if strings.EqualFold(s, "all") {
		return "all"
	}
	return s
}

// ParseWorkflowStep parses arrow syntax such as "architect -> coder: assign & scope"
// or "coder <-> reviewer: discuss & review" (supports ->, <->, →, ↔ and optional : or | label).
func ParseWorkflowStep(raw string) (WorkflowStep, error) {
	s := strings.TrimSpace(unquoteYAML(raw))
	if s == "" {
		return WorkflowStep{}, fmt.Errorf("empty workflow step")
	}

	var arrow string
	var bidir bool
	idx := -1
	for _, cand := range []struct {
		sym   string
		bidir bool
	}{
		{"<->", true},
		{"↔", true},
		{"->", false},
		{"→", false},
	} {
		if pos := strings.Index(s, cand.sym); pos >= 0 && (idx < 0 || pos < idx) {
			arrow = cand.sym
			bidir = cand.bidir
			idx = pos
		}
	}
	if idx < 0 {
		return WorkflowStep{}, fmt.Errorf("invalid workflow step %q: expected '->' or '<->'", raw)
	}

	from := normalizeEndpoint(s[:idx])
	rhs := strings.TrimSpace(s[idx+len(arrow):])
	toRaw := rhs
	label := ""

	sepIdx := strings.IndexAny(rhs, ":|")
	if sepIdx >= 0 {
		toRaw = rhs[:sepIdx]
		label = strings.TrimSpace(rhs[sepIdx+1:])
	}
	to := normalizeEndpoint(toRaw)
	if from == "" || to == "" {
		return WorkflowStep{}, fmt.Errorf("invalid workflow step %q: missing endpoint", raw)
	}
	if strings.ContainsAny(from, " \t") || strings.ContainsAny(to, " \t") {
		return WorkflowStep{}, fmt.Errorf("invalid workflow step %q: endpoint cannot contain spaces", raw)
	}
	return WorkflowStep{
		From:          from,
		To:            to,
		Bidirectional: bidir,
		Label:         label,
	}, nil
}

// EffectiveWorkflow returns the explicit workflow steps from team.md, or synthesizes
// a sensible default collaboration flow (returning inferred=true) when none are defined.
func (t *Team) EffectiveWorkflow() ([]WorkflowStep, bool) {
	if len(t.Workflow) > 0 {
		return slices.Clone(t.Workflow), false
	}
	if t.Lead == "" {
		return nil, true
	}
	steps := []WorkflowStep{{From: "user", To: t.Lead, Label: "requirements"}}
	for _, name := range t.memberNames() {
		if name == t.Lead {
			continue
		}
		label := strings.TrimSpace(t.Members[name].Role)
		if label == "" {
			label = "collaborate"
		}
		steps = append(steps, WorkflowStep{From: t.Lead, To: name, Label: label})
	}
	return steps, true
}

func parseWorkflowField(s string) (string, string, bool) {
	before, after, ok := strings.Cut(s, ":")
	if !ok {
		return "", "", false
	}
	key := strings.TrimSpace(before)
	switch key {
	case "from", "to", "label", "via", "note", "bidirectional", "mode":
		return key, strings.TrimSpace(after), true
	default:
		return "", "", false
	}
}

func applyWorkflowField(step *WorkflowStep, key, val string, lineNo int) error {
	v := unquoteYAML(val)
	switch key {
	case "from":
		step.From = normalizeEndpoint(v)
	case "to":
		step.To = normalizeEndpoint(v)
	case "label", "via", "note":
		step.Label = v
	case "bidirectional":
		b, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("line %d: invalid bool for bidirectional", lineNo)
		}
		step.Bidirectional = b
	case "mode":
		switch strings.ToLower(v) {
		case "bidirectional", "both", "<->", "↔":
			step.Bidirectional = true
		case "directed", "oneway", "one-way", "->", "→":
			step.Bidirectional = false
		default:
			return fmt.Errorf("line %d: invalid workflow mode %q", lineNo, v)
		}
	default:
		return fmt.Errorf("line %d: invalid workflow field %q", lineNo, key)
	}
	return nil
}

func (t *Team) decodeWorkflow(items []*field) error {
	for _, item := range items {
		if item.key != "-" {
			return fmt.Errorf("line %d: expected '- from -> to' item in workflow", item.line)
		}
		var step WorkflowStep
		fields := item.children
		if key, val, ok := parseWorkflowField(item.value); ok {
			fields = append([]*field{{key: key, value: val, line: item.line}}, fields...)
		} else if item.value != "" || len(item.children) == 0 {
			var err error
			step, err = ParseWorkflowStep(item.value)
			if err != nil {
				return fmt.Errorf("line %d: %w", item.line, err)
			}
		}
		if err := uniqueKeys(fields); err != nil {
			return err
		}
		for _, child := range fields {
			if err := applyWorkflowField(&step, child.key, child.value, child.line); err != nil {
				return err
			}
		}
		t.Workflow = append(t.Workflow, step)
	}
	return nil
}
