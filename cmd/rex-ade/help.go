package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/smarticen/rex-ade/internal/terminal"
)

func (c *console) usage() {
	c.heading("rex-ade", version)
	c.section("Workspace")
	if c.width < 54 {
		c.commands("manage", "open", "start", "tasks", "resume")
		c.section("rex-ade task")
		c.commands("new", "list", "show", "rename", "resume", "close", "archive", "delete")
		c.section("Team")
		c.commands("board", "status", "spawn", "delegate", "team")
		c.section("Messages")
		c.commands("send", "reply", "say", "chat", "listen", "inbox", "receive", "watch", "flush", "resolve")
	} else {
		command := func(name, description string) {
			c.description("  "+c.ink(terminal.Text, name), description, 22)
		}
		command("manage", "Browse projects and tasks")
		command("open [dir]", "Open a project")
		command("start [@role ...]", "Start a team in this tab")
		command("tasks [--table]", "Browse or print tasks")
		command("resume [task]", "Focus or restore a task")
		command("task", "new, list, show, rename, resume, close, archive, delete")
		c.section("Team")
		command("board", "View the workflow")
		command("status", "Inspect agents and queues")
		command("spawn @role", "Add a teammate")
		command("delegate @role job", "Run one assignment")
		command("team", "path, edit, validate, member, history, undo")
		c.section("Messages")
		command("send @role text", "Send now or use --queue")
		command("reply ID text", "Reply to the sender")
		command("say text", "Message teammates in this tab")
		command("chat, listen", "Read or wait for messages")
		command("inbox, receive", "Inspect or claim queued messages")
		command("watch, flush", "Retry queues or one recipient")
		command("resolve ID", "submitted or cancelled")
	}
	c.section("Assignments")
	c.commands("accept", "progress", "blocked", "complete", "fail", "ready", "history")
	c.section("Tools")
	c.commands("setup", "doctor", "version")
}

func (c *console) commands(names ...string) {
	var line string
	for _, name := range names {
		if line != "" && terminal.Width(line)+terminal.Width(name)+4 > c.width {
			c.line("  " + line)
			line = ""
		}
		if line != "" {
			line += "  "
		}
		line += c.ink(terminal.Text, name)
	}
	c.line("  " + line)
}

func (c *console) flagHelp(fs *flag.FlagSet) {
	c.heading("rex-ade "+fs.Name(), "")
	var options []*flag.Flag
	column := 0
	fs.VisitAll(func(f *flag.Flag) {
		options = append(options, f)
		column = max(column, terminal.Width(flagLabel(f))+4)
	})
	if len(options) > 0 {
		c.line("")
	}
	for _, f := range options {
		_, desc := flag.UnquoteUsage(f)
		switch f.DefValue {
		case "", "0", "0s", "false":
		default:
			desc += " (default " + f.DefValue + ")"
		}
		c.description("  "+c.ink(terminal.Text, flagLabel(f)), desc, column)
	}
}

func flagLabel(f *flag.Flag) string {
	name, _ := flag.UnquoteUsage(f)
	if name != "" {
		name = " " + strings.ToUpper(name)
	}
	return "--" + f.Name + name
}

func printUsage() {
	if c := tty(os.Stdout); c != nil {
		c.usage()
		return
	}
	fmt.Print(`rex-ade — Explicit, zero-daemon Agentic Development Environment for Rex

Usage:
  rex-ade setup [--rex-config-dir DIR] [--no-rex-config]  Install Rex actions and SKILL.md
  rex-ade doctor [--write-harnesses] [--json]   Detect locally installed agent CLIs (codex, claude, agy, dsh, opencode, pi)
  rex-ade start [--name NAME] [--team FILE] [--no-board] [--board-ratio N] [--keep-shell] [@role ...]  Start a task tab (reusing project team.md if present, or blank group chat; --team FILE overrides)
  rex-ade resume [task] [--here|--new-tab] [--last] [--all] [--fresh] [--all-panes] [--table]  Restore a closed task layout and agent chat sessions
  rex-ade tasks [--here] [--all] [--status active|closed|archived] [--json] [--table]  Open the floating manager or list managed tasks
  rex-ade manage [--tab tasks|projects] [--scope all|active|closed|here] [--inside]  Open the project tree in this Rex window
  rex-ade board [--sidebar] [--team-file FILE] [--once] [--json] [--no-color]  Show live repos, tab members, and effective team.md workflow (session > project)
  rex-ade delegate @role "assignment"           Run one worker and return its report
  rex-ade open [dir]                            Open or focus project session (single-repo or multi-repo workspace)
  rex-ade task new <name> [--worktree]          Open a task tab (reusing project team.md if present) and launch the lead agent
  rex-ade task list|show|resume|rename|archive|delete|close ...  Manage task lifecycle and layout snapshots
  rex-ade spawn @<member> [flags]               Spawn a member from the effective team.md (session override > project default) into the sidebar slot pool
  rex-ade say "message" [--steer|--queue] [--wait 90s] | chat | listen  Talk to teammates in this tab
  rex-ade send @<alias> "<msg>" [--expect-reply] [--steer|--queue] [--wait 90s]  Send (default steer on codex/claude/pi) or queue one line
  rex-ade reply <msg_id> "<msg>" [--steer|--queue] [--wait 90s]  Route reply back to the original sender
  rex-ade watch [10m]                           Retry managed queues for a limited time
  rex-ade flush --block <block_id>              Flush queued inbox messages when OSC 7501 is idle/done
  rex-ade status [--json] [--all]               Show managed agents and live states
  rex-ade accept|progress|blocked|complete|fail [text]
  rex-ade history [--all] | inbox [--all]       Show results or pending messages for this task
  rex-ade ready | receive
  rex-ade resolve <message-id> submitted|cancelled
  rex-ade team <path|edit|validate|member|history|undo> [--scope project|session] [--file FILE]
  rex-ade version                               Print rex-ade version
`)
}
