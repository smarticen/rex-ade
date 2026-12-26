package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/smarticen/rex-ade/internal/mailbox"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/terminal"
)

func parseFlags(flags *flag.FlagSet, args []string) {
	if c := tty(flags.Output()); c != nil {
		flags.Usage = func() { c.flagHelp(flags) }
	}
	var options, positionals []string
	for index := 0; index < len(args); index++ {
		arg := args[index]
		if arg == "--" {
			positionals = append(positionals, args[index+1:]...)
			break
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			positionals = append(positionals, arg)
			continue
		}
		options = append(options, arg)
		name, _, assigned := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		option := flags.Lookup(name)
		if option == nil || assigned {
			continue
		}
		if boolean, ok := option.Value.(interface{ IsBoolFlag() bool }); ok && boolean.IsBoolFlag() {
			continue
		}
		if index+1 >= len(args) {
			fatal(fmt.Errorf("missing value for %s", arg))
		}
		index++
		options = append(options, args[index])
	}
	if err := flags.Parse(append(append(options, "--"), positionals...)); err != nil {
		fatal(err)
	}
}

func manage(m *mailbox.Manager, command string, args []string) error {
	enc := json.NewEncoder(os.Stdout)
	block := os.Getenv("REX_BLOCK")
	switch command {
	case "history", "inbox":
		if len(args) != 0 {
			if len(args) != 1 || args[0] != "--all" {
				return fmt.Errorf("usage: rex-ade %s [--all]", command)
			}
			block = ""
		}
		reg, err := state.Snapshot(m.Paths.StateDir)
		if err != nil {
			return err
		}
		return writeActivity(enc, reg, block, command)
	case "resolve":
		if len(args) != 2 {
			return fmt.Errorf("resolve <id> submitted|cancelled")
		}
		if err := m.Resolve(args[0], args[1]); err != nil {
			return err
		}
		if c := tty(os.Stdout); c != nil {
			c.notice(stateInk(args[1]), args[1], args[0])
		}
		return nil
	case "receive":
		msg, err := m.Receive(block)
		if err != nil || msg.ID == "" {
			return err
		}
		return enc.Encode(msg)
	}
	phase := map[string]string{"accept": "accepted", "progress": "working", "blocked": "blocked", "complete": "completed", "fail": "failed", "ready": "ready"}[command]
	if err := m.FinishTurn(block, phase, strings.Join(args, " ")); err != nil {
		return err
	}
	if c := tty(os.Stdout); c != nil {
		if phase == "ready" {
			c.notice(terminal.Good, "Acknowledged", block)
		} else {
			c.notice(stateInk(phase), phase, block)
		}
	}
	return nil
}

func cmdStatus(manager *mailbox.Manager, args []string) {
	flags := flag.NewFlagSet("status", flag.ExitOnError)
	asJSON := flags.Bool("json", false, "JSON")
	all := flags.Bool("all", false, "include all tasks")
	details := flags.Bool("details", false, "show Rex state, phase and pane IDs in the terminal")
	session := flags.String("session", "", "session ID")
	window := flags.String("window", "", "window ID")
	source := flags.String("block", "", "source Rex pane")
	parseFlags(flags, args)
	if flags.NArg() > 0 {
		fatal(fmt.Errorf("unexpected %s argument %q", flags.Name(), flags.Arg(0)))
	}
	explicit := *source != "" || *session != "" || *window != ""
	if *all && explicit {
		fatal(fmt.Errorf("cannot combine --all with --block, --session or --window"))
	}
	if *source != "" {
		cur, err := rex.Inspect(manager.Client, *source)
		if err != nil {
			fatal(err)
		}
		if (*session != "" && *session != cur.SessionID) || (*window != "" && *window != cur.WindowID) {
			fatal(fmt.Errorf("Rex pane changed tabs"))
		}
		*session, *window = cur.SessionID, cur.WindowID
	}
	registry, err := state.Snapshot(manager.Paths.StateDir)
	if err != nil {
		fatal(err)
	}
	var member *state.Agent
	if *source != "" {
		member = currentMember(registry, *source)
	} else if !*all && !explicit {
		member = currentMember(registry, os.Getenv("REX_BLOCK"))
	}
	rows := collectStatus(manager.Client, registry, member, *session, *window)
	if *asJSON {
		if err := json.NewEncoder(os.Stdout).Encode(rows); err != nil {
			fatal(err)
		}
		return
	}
	if c := tty(os.Stdout); c != nil {
		c.status(rows, registry, *details)
		return
	}
	fmt.Println("TASK  AGENT  BLOCK  PHASE  REX  PENDING  RESULT")
	for _, item := range rows {
		fmt.Printf("%s  %s  %s  %s  %s  %t  %s\n", terminal.Clean(item.Task), terminal.Clean(item.Alias), terminal.Clean(item.Block), terminal.Clean(item.Phase), terminal.Clean(string(item.Status)), item.Pending, terminal.Clean(item.Result))
	}
}
