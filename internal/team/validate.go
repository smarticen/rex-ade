package team

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/smarticen/rex-ade/internal/config"
)

type ValidationIssue struct {
	Field   string
	Message string
}

func (v ValidationIssue) String() string { return v.Field + ": " + v.Message }

type validation []ValidationIssue

func (v *validation) report(field, format string, args ...any) {
	*v = append(*v, ValidationIssue{Field: field, Message: fmt.Sprintf(format, args...)})
}

func (v *validation) option(field, value string, choices ...string) bool {
	if value == "" {
		return true
	}
	if slices.Contains(choices, value) {
		return true
	}
	v.report(field, "must be one of %s, got %q", strings.Join(choices, "|"), value)
	return false
}

// Validate checks the layout, member commands and workflow in a stable order.
// A nil registry skips local harness checks for offline validation.
func (t *Team) Validate(reg *config.HarnessRegistry) []ValidationIssue {
	var issues validation
	issues.option("layout.mode", t.Layout.Mode, "sidebar", "tabs")
	if n := t.Layout.MaxPanes; n < 1 || n > 12 {
		issues.report("layout.max_panes", "must be between 1 and 12, got %d", n)
	}
	if n := t.Layout.BoardRatio; n != 0 && (n < 10 || n > 45) {
		issues.report("layout.board_ratio", "must be between 10 and 45, got %d", n)
	}
	if len(t.Members) == 0 {
		issues.report("members", "at least one member must be defined")
	}
	if t.Lead == "" {
		issues.report("lead", "lead member is required")
	} else if _, ok := t.Members[t.Lead]; !ok {
		issues.report("lead", "lead %q is not defined in members", t.Lead)
	}

	aliases := map[string]bool{}
	for _, name := range t.memberNames() {
		alias := AliasKey(name)
		switch {
		case !validMemberName(name):
			issues.report("members."+name, "invalid member name")
		case strings.EqualFold(name, "user") || strings.EqualFold(name, "all"):
			issues.report("members."+name, "reserved workflow endpoint")
		case aliases[alias]:
			issues.report("members."+name, "member aliases must be distinct ignoring case")
		}
		aliases[alias] = true
		member := t.Members[name]
		issues.member(name, member, reg)
		if name == t.Lead && reg != nil {
			if h, ok := reg.Resolve(member.Harness); ok && !h.SupportsContext() {
				issues.report("lead", "harness %q needs a startup context flag", h.Name)
			}
		}
	}
	for i, step := range t.Workflow {
		issues.step(i, step, t.Members)
	}
	return issues
}

// AliasKey groups labels exactly as strings.EqualFold does during delivery.
// SimpleFold cycles in increasing order. The wrap gives the smallest rune
// in the group, including groups with several lowercase forms (Σ, σ, ς).
func AliasKey(label string) string {
	return strings.Map(func(r rune) rune {
		for {
			next := unicode.SimpleFold(r)
			if next <= r {
				return next
			}
			r = next
		}
	}, label)
}

func validMemberName(name string) bool {
	return name != "" && name != "-" && !strings.ContainsAny(name, "@:#|→↔") && !strings.Contains(name, "->") &&
		strings.IndexFunc(name, unicode.IsSpace) < 0 && strings.IndexFunc(name, unicode.IsControl) < 0
}

// Validate also applies the team rules to command-line member overrides.
func (m Member) Validate(reg *config.HarnessRegistry) []ValidationIssue {
	var issues validation
	issues.member(m.Name, m, reg)
	return issues
}

func (v *validation) member(name string, m Member, reg *config.HarnessRegistry) {
	prefix := "members." + name + "."
	if m.Repo == ".." || strings.ContainsAny(m.Repo, "/\\") || strings.IndexFunc(m.Repo, unicode.IsControl) >= 0 {
		v.report(prefix+"repo", "expected a direct repository name")
	}
	v.option(prefix+"reasoning", m.Reasoning, "low", "medium", "high", "xhigh")
	v.option(prefix+"lifecycle", m.Lifecycle, "teammate", "ephemeral")
	v.option(prefix+"worktree", m.Worktree, "inherit", "isolated")
	valid := v.option(prefix+"permission", m.Permission, "collaborate", "native", "readonly", "auto", "full")
	if m.Harness == "" {
		v.report(prefix+"harness", "harness is required")
	} else if reg != nil && valid {
		// Construct argv exactly as launch does, without starting the agent.
		if _, err := reg.BuildCommand(m.Harness, m.Model, m.Reasoning, m.Permission); err != nil {
			v.report(prefix+"harness", "%s", err)
		}
	}
}

func (v *validation) step(index int, step WorkflowStep, members map[string]Member) {
	prefix := fmt.Sprintf("workflow[%d]", index)
	if step.From == "" {
		v.report(prefix+".from", "source endpoint is required")
	} else if step.From == "all" {
		v.report(prefix+".from", "'all' cannot be a workflow source")
	} else if _, ok := members[step.From]; !ok && step.From != "user" {
		v.report(prefix+".from", "member %q is not defined in members", step.From)
	}
	if step.To == "" {
		v.report(prefix+".to", "target endpoint is required")
	} else if _, ok := members[step.To]; !ok && step.To != "user" && step.To != "all" {
		v.report(prefix+".to", "member %q is not defined in members", step.To)
	}
	if step.From != "" && step.From == step.To {
		v.report(prefix, "self-loop on %q is not allowed", step.From)
	}
	if step.Bidirectional && step.To == "all" {
		v.report(prefix, "bidirectional workflow cannot target 'all'")
	}
}
