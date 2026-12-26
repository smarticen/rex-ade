package main

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/smarticen/rex-ade/internal/display"
	"github.com/smarticen/rex-ade/internal/mailbox"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/terminal"
)

func (c *console) status(rows []statusRow, reg *state.Registry, details bool) {
	if len(rows) == 0 {
		c.line("No active agents")
		return
	}
	// Legacy task names can coincide. Add a key only where the displayed
	// title would otherwise merge two different rosters.
	titles, owners := map[string]string{}, map[string]string{}
	for _, row := range rows {
		key := row.TaskKey()
		if _, seen := titles[key]; seen {
			continue
		}
		name := cmp.Or(display.TaskTitle(reg.Tasks[key]), terminal.Clean(row.Task), terminal.Clean(key), "Agents")
		titles[key] = name
		if _, seen := owners[name]; seen {
			owners[name] = ""
		} else {
			owners[name] = key
		}
	}
	slices.SortStableFunc(rows, func(a, b statusRow) int { return cmp.Compare(a.TaskKey(), b.TaskKey()) })
	for i, row := range rows {
		key := row.TaskKey()
		if i == 0 || key != rows[i-1].TaskKey() {
			if i > 0 {
				c.line("")
			}
			title, detail := titles[key], ""
			if owners[title] == "" {
				detail = key
			} else if t := reg.Tasks[key]; t != nil {
				detail = display.ProjectName(t.Root, t.Project)
			}
			if detail != "" && detail != title {
				c.line(c.ink(terminal.Muted, detail+" / ") + c.ink(terminal.Bold, title))
			} else {
				c.heading(title, "")
			}
		}
		activity := display.MemberActivity(row.Status, row.Phase)
		queue := ""
		if row.Pending {
			status := "pending"
			if row.queueHead == "uncertain" || row.queueHead == "queued" {
				status = row.queueHead
			}
			queue = c.ink(stateInk(status), status)
		}
		c.pair("  "+c.ink(terminal.Text, row.Alias), c.ink(activity.Tone, activity.Glyph+" "+activity.Label), queue)
		c.memberField("Result", row.Result)
		if details {
			c.memberField("Rex", string(row.Status))
			c.memberField("Phase", row.Phase)
			c.memberField("Pane", row.Block)
		}
	}
}

func (c *console) chat(messages []mailbox.Message) {
	if len(messages) == 0 {
		c.line("No messages")
		return
	}
	now := time.Now()
	for i, msg := range messages {
		if i > 0 {
			c.line("")
		}
		route := c.ink(terminal.Text, msg.FromAlias)
		if msg.ToAlias != "" {
			route += c.ink(terminal.Subtle, " to "+msg.ToAlias)
		}
		c.pair(route, c.ink(terminal.Muted, taskStamp(msg.CreatedAt, now)))
		c.line("  " + c.ink(terminal.Text, msg.Body))
	}
}

func (c *console) delivery(res mailbox.DeliveryResult) {
	msg := res.Message
	label := msg.Status
	if msg.InReplyTo != "" {
		label = "reply " + label
	}
	if res.Steered {
		label += " (steered)"
	}
	left := c.ink(stateInk(msg.Status), strings.TrimSpace(label))
	if msg.ToAlias != "" {
		left += c.ink(terminal.Text, " to "+msg.ToAlias)
	}
	c.pair(left, c.ink(terminal.Subtle, msg.ID))
}
