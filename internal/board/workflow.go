package board

import (
	"cmp"
	"slices"
	"strings"

	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/team"
)

// Stable task IDs preserve chat through restores, while legacy messages
// without task IDs are scoped by the original registered sender/recipient.
func (s Snapshot) includes(msg state.Message, reg *state.Registry, taskID string) bool {
	if taskID != "" && msg.TaskID != "" {
		return msg.TaskID == taskID
	}
	for _, id := range []string{msg.FromBlock, msg.ToBlock} {
		a := reg.Agents[id]
		if a == nil {
			continue
		}
		if taskID != "" && a.TaskID != "" {
			if taskID == a.TaskID {
				return true
			}
		} else if s.inScope(a) {
			return true
		}
	}
	return false
}

func (s *Snapshot) readActivity(reg *state.Registry, taskID string) map[string]int {
	const limit = 6
	pending := map[string]int{}
	groups := map[string]int{}
	// A broadcast has one visible row, but delivery is per recipient.
	severity := map[string]int{"queued": 1, "uncertain": 2, "failed": 3}
	for _, msg := range slices.Backward(reg.Messages) {
		queued := msg.Status == "queued" || msg.Status == "uncertain"
		if !queued && msg.Group == "" && len(s.Recent) >= limit {
			continue
		}
		if !s.includes(msg, reg, taskID) {
			continue
		}
		if queued {
			pending[msg.ToBlock]++
		}
		if idx, ok := groups[msg.Group]; ok {
			if severity[msg.Status] > severity[s.Recent[idx].Status] {
				s.Recent[idx].Status = msg.Status
			}
			continue
		}
		if len(s.Recent) >= limit {
			continue
		}
		if msg.Group != "" {
			groups[msg.Group] = len(s.Recent)
			msg.ToAlias = "@all"
		}
		s.Recent = append(s.Recent, ActivityItem{
			From: cmp.Or(msg.FromAlias, "user"), To: msg.ToAlias, Body: msg.Body,
			Group: msg.Group != "", Status: msg.Status, CreatedAt: msg.CreatedAt,
		})
	}
	// Preserve chronological JSON output even though the sidebar shows newest first.
	slices.Reverse(s.Recent)
	return pending
}

func (s *Snapshot) readWorkflow(roster *team.Team) {
	// Endpoints in team.md need not match the pane aliases. In particular
	// a lead which authored a new team keeps its original pane label.
	names := map[string]string{team.AliasKey("user"): "user"}
	if s.ActiveCount > 1 {
		names[team.AliasKey("all")] = "all"
	}
	lead := ""
	for _, m := range s.Members {
		base := baseMemberName(m.Name, roster.Members)
		key := team.AliasKey(base)
		if names[key] == "" || m.Name == base {
			names[key] = m.Name
		}
		names[team.AliasKey(m.Name)] = m.Name
		if m.Lead {
			lead = m.Name
			if roster.Lead != "" {
				names[team.AliasKey(roster.Lead)] = lead
			}
		}
	}
	var latestFrom, latestTo string
	if len(s.Recent) > 0 {
		last := s.Recent[len(s.Recent)-1]
		latestFrom = strings.TrimPrefix(last.From, "@")
		latestTo = strings.TrimPrefix(last.To, "@")
	}
	referenced := map[string]bool{}
	edge := func(from, to, label string, both bool) {
		if from == "" || to == "" {
			return
		}
		recent := strings.EqualFold(from, latestFrom) && strings.EqualFold(to, latestTo) ||
			both && strings.EqualFold(to, latestFrom) && strings.EqualFold(from, latestTo)
		s.Workflow = append(s.Workflow, WorkflowEdge{
			From: from, To: to, Bidirectional: both, Label: label, Active: s.ActiveCount > 0, Recent: recent,
		})
		referenced[from], referenced[to] = true, true
	}
	if s.TeamSource == "team.md" {
		steps, inferred := roster.EffectiveWorkflow()
		s.WorkflowInferred = inferred
		for _, step := range steps {
			edge(names[team.AliasKey(step.From)], names[team.AliasKey(step.To)], step.Label, step.Bidirectional)
		}
	}
	for _, member := range s.Members {
		if member.Active && !member.Lead && !referenced[member.Name] {
			edge(lead, member.Name, cmp.Or(member.Role, "collaborate"), false)
		}
	}
	if s.TeamSource == "team.md" && len(s.Workflow) == 0 {
		edge("user", lead, "requirements & delivery", false)
	}
}

func baseMemberName(name string, members map[string]team.Member) string {
	if _, ok := members[name]; ok {
		return name
	}
	for k := range members {
		if strings.EqualFold(k, name) {
			return k
		}
	}
	if idx := strings.LastIndexByte(name, '-'); idx > 0 {
		suffix := name[idx+1:]
		allDigits := len(suffix) > 0
		for i := 0; i < len(suffix); i++ {
			if suffix[i] < '0' || suffix[i] > '9' {
				allDigits = false
				break
			}
		}
		if allDigits {
			base := name[:idx]
			if _, ok := members[base]; ok {
				return base
			}
		}
	}
	return name
}
