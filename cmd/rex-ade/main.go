package main

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/layout"
	"github.com/smarticen/rex-ade/internal/mailbox"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/terminal"
)

var version = "dev"

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(0)
	}

	cmd, args := os.Args[1], os.Args[2:]
	switch cmd {
	case "version", "--version", "-v":
		fmt.Println(version)
		return
	case "-h", "--help", "help":
		printUsage()
		return
	}

	paths, err := config.DefaultPaths()
	if err != nil {
		fatal(err)
	}
	if cmd == "setup" {
		cmdSetup(paths, args)
		return
	}
	switch cmd {
	case "chat", "listen", "receive":
		if len(args) > 0 {
			fatal(fmt.Errorf("unexpected %s argument %q", cmd, args[0]))
		}
	}
	captureEnvSession(paths)
	reg, err := commandRegistry(paths.HarnessesCfg, cmd, args)
	if err != nil {
		fatal(err)
	}
	client := rex.NewCLIClient()
	sched := &layout.Scheduler{Client: client, Paths: paths, Registry: reg, Warn: func(err error) {
		if c := tty(os.Stderr); c != nil {
			c.notice(terminal.Warn, "Notice", err.Error())
			return
		}
		fmt.Fprintln(os.Stderr, "rex-ade:", err)
	}}
	mb := &mailbox.Manager{Client: client, Paths: paths, Registry: reg, Wait: mailbox.DefaultWait}

	switch cmd {
	case "_palette":
		if err := runPalette(sched, args, os.Stdout); err != nil {
			fatal(err)
		}
	case "board":
		cmdBoard(client, paths, reg, args)
	case "doctor", "harnesses":
		cmdDoctor(paths, reg, args)
	case "_worker":
		if err := layout.RunWorker(paths.StateDir, os.Getenv("REX_BLOCK"), args); err != nil {
			fatal(err)
		}
	case "delegate":
		if len(args) < 2 {
			fatal(fmt.Errorf("usage: rex-ade delegate @role 'assignment'"))
		}
		report, err := sched.Delegate(os.Getenv("REX_BLOCK"), args[0], strings.Join(args[1:], " "), client.WaitBlock)
		if err != nil {
			fatal(err)
		}
		fmt.Println(terminal.PlainText(report))
	case "start":
		cmdStart(sched, paths, args)
	case "resume":
		cmdResume(sched, paths, args)
	case "tasks":
		cmdTaskList(sched, args)
	case "manage":
		cmdManage(client, sched, paths, args)
	case "open":
		cmdOpen(sched, args)
	case "task":
		cmdTask(sched, paths, args)
	case "spawn":
		cmdSpawn(sched, paths, args)
	case "say":
		cmdSay(mb, args)
	case "chat":
		_, messages, err := mb.Room(os.Getenv("REX_BLOCK"))
		if err != nil {
			fatal(err)
		}
		if c := tty(os.Stdout); c != nil {
			c.chat(messages)
			return
		}
		for _, message := range messages {
			fmt.Printf("%s → %s  %s\n", terminal.Clean(message.FromAlias), terminal.Clean(message.ToAlias), terminal.Clean(message.Body))
		}
	case "listen":
		message, err := mb.Listen(os.Getenv("REX_BLOCK"), 2*time.Minute)
		if err != nil {
			fatal(err)
		}
		if message.ID != "" {
			fmt.Println(terminal.Clean(mailbox.FormatWireMessage(message)))
		}
	case "send":
		cmdSend(mb, args)
	case "reply":
		cmdReply(mb, args)
	case "watch":
		cmdWatch(mb, args)
	case "flush":
		cmdFlush(mb, args)
	case "status":
		cmdStatus(mb, args)
	case "accept", "progress", "blocked", "complete", "fail", "inbox", "resolve", "history", "ready", "receive":
		if err := manage(mb, cmd, args); err != nil {
			fatal(err)
		}
	case "team":
		cmdTeam(client, paths, reg, args)
	default:
		if c := tty(os.Stderr); c != nil {
			c.notice(terminal.Bad, "Unknown command", cmd)
		} else {
			fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", terminal.Clean(cmd))
		}
		printUsage()
		os.Exit(1)
	}
}

// Registry-only commands must remain usable while a harness configuration
// is being repaired. Only delivery needs the optional steering preferences.
func commandRegistry(path, command string, args []string) (*config.HarnessRegistry, error) {
	sub := ""
	if len(args) > 0 {
		sub = args[0]
	}
	switch command {
	case "_worker", "open", "status", "chat", "history", "inbox", "resolve", "receive", "listen",
		"accept", "progress", "blocked", "complete", "fail", "ready":
		return nil, nil
	case "team":
		if sub != "validate" && sub != "member" {
			return nil, nil
		}
	case "task":
		switch sub {
		case "rename", "archive", "delete", "rm", "close":
			return nil, nil
		}
	case "send", "say", "reply", "flush", "watch":
		return config.LoadHarnessRegistry(path, nil)
	}
	return config.LoadLaunchRegistry(path)
}

func captureEnvSession(paths config.Paths) {
	blockID := os.Getenv("REX_BLOCK")
	if blockID == "" {
		return
	}
	sid := os.Getenv("CODEX_THREAD_ID")
	if sid == "" {
		sid = os.Getenv("CODEX_SESSION_ID")
	}
	if sid == "" {
		return
	}
	_, _ = state.BindAgentSession(paths.StateDir, blockID, sid)
}

func fatal(err error) {
	if c := tty(os.Stderr); c != nil {
		message := terminal.PlainText(err.Error())
		first, rest, _ := strings.Cut(message, "\n")
		c.notice(terminal.Bad, "Error", first)
		if rest != "" {
			c.line(rest)
		}
	} else {
		fmt.Fprintf(os.Stderr, "rex-ade error: %s\n", terminal.PlainText(err.Error()))
	}
	os.Exit(1)
}
