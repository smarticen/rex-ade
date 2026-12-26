package main

import (
	"cmp"
	"encoding/json"
	"slices"

	"github.com/smarticen/rex-ade/internal/mailbox"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
)

// Explicit --all and ordinary shells keep the workspace-wide view. A managed
// pane defaults to its task even if another tab has the same member names.
func currentMember(reg *state.Registry, block string) *state.Agent {
	a := reg.Agents[block]
	if block == "" || a == nil || a.Released {
		return nil
	}
	return a
}

func writeActivity(enc *json.Encoder, reg *state.Registry, block, command string) error {
	member := currentMember(reg, block)
	if command == "history" {
		if member == nil {
			return enc.Encode(reg.Results)
		}
		results := []state.Agent{}
		for i := range reg.Results {
			if member.SameTask(&reg.Results[i]) {
				results = append(results, reg.Results[i])
			}
		}
		return enc.Encode(results)
	}
	for _, msg := range reg.Messages {
		if msg.Status != "queued" && msg.Status != "uncertain" {
			continue
		}
		if member != nil && !member.IncludesMessage(msg, reg.Agents[msg.ToBlock]) {
			continue
		}
		if err := enc.Encode(msg); err != nil {
			return err
		}
	}
	return nil
}

type statusRow struct {
	*state.Agent
	Status    rex.ProgramStatus
	Pending   bool
	queueHead string // scoped TTY detail, omitted from the JSON contract
}

func collectStatus(client mailbox.Transport, reg *state.Registry, member *state.Agent, session, window string) []statusRow {
	pending := make(map[string]string)
	for _, msg := range reg.Messages {
		recipient := reg.Agents[msg.ToBlock]
		if msg.Status == "submitted" || msg.Status == "cancelled" || !recipient.IncludesMessage(msg, recipient) {
			continue
		}
		if _, seen := pending[msg.ToBlock]; !seen {
			pending[msg.ToBlock] = msg.Status
		}
	}
	rows := []statusRow{}
	for _, a := range reg.Agents {
		if a == nil || a.Released || (window != "" && a.Window != window) || (session != "" && a.Session != session) {
			continue
		}
		if member != nil && !member.SameRoom(a) {
			continue
		}
		block, err := client.GetBlock(a.Block)
		status := rex.ProgramStatus("unavailable")
		if err == nil && a.Matches(block) {
			status = block.ProgramStatus
		}
		head, queued := pending[a.Block]
		rows = append(rows, statusRow{Agent: a, Status: status, Pending: queued, queueHead: head})
	}
	slices.SortFunc(rows, func(a, b statusRow) int {
		if a.Task != b.Task {
			return cmp.Compare(a.Task, b.Task)
		}
		if a.Lead != b.Lead {
			if a.Lead {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(a.Alias, b.Alias), cmp.Compare(a.Block, b.Block))
	})
	return rows
}
