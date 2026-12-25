package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/smarticen/rex-ade/internal/layout"
	"github.com/smarticen/rex-ade/internal/mailbox"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
)

func parseFlags(flags *flag.FlagSet, args []string) {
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
func closeTask(scheduler *layout.Scheduler, query string) error {
	registry, err := state.Open(scheduler.Paths.StateDir)
	if err != nil {
		return err
	}
	defer registry.Close()
	window := query
	var task *state.Task
	if t, findErr := registry.FindTask(query); findErr == nil && t != nil && t.WindowID != "" {
		task = t
		window = t.WindowID
	}
	var session string
	for _, agent := range registry.Agents {
		if agent.Window == window && agent.Lead && !agent.Released {
			if agent.Manual {
				return fmt.Errorf("close manually created tabs in Rex")
			}
			session = agent.Session
		}
	}
	if session == "" || window == "" {
		return fmt.Errorf("unmanaged task")
	}
	blocks, err := scheduler.Client.ListBlocks(session, window)
	if err != nil {
		return err
	}
	if len(blocks) == 0 {
		return fmt.Errorf("empty task")
	}
	for _, block := range blocks {
		agent := registry.Agents[block.ID]
		if !agent.Matches(block) || agent.Window != window || agent.Session != session || registry.Pending(block.ID) != nil || agent.Awaiting {
			return fmt.Errorf("unmanaged pane or pending message in %s", block.ID)
		}
	}
	if err := scheduler.Client.CloseWindow(window); err != nil {
		return err
	}
	now := time.Now().UTC()
	for _, agent := range registry.Agents {
		if agent.Window == window && agent.Session == session {
			agent.Released = true
		}
	}
	if task == nil {
		task = registry.FindTaskByWindow(session, window)
	}
	if task != nil {
		task.Status = state.TaskStatusClosed
		task.ClosedAt = now
		task.UpdatedAt = now
	}
	return registry.Save()
}
func manage(manager *mailbox.Manager, command string, args []string) error {
	registry, err := state.Open(manager.Paths.StateDir)
	if err != nil {
		return err
	}
	defer registry.Close()
	encoder := json.NewEncoder(os.Stdout)
	switch command {
	case "history":
		return encoder.Encode(registry.Results)
	case "inbox":
		for _, message := range registry.Messages {
			if message.Status == "queued" || message.Status == "uncertain" {
				if err := encoder.Encode(message); err != nil {
					return err
				}
			}
		}
		return nil
	case "resolve":
		if len(args) != 2 || (args[1] != "submitted" && args[1] != "cancelled") {
			return fmt.Errorf("resolve <id> submitted|cancelled")
		}
		for index := range registry.Messages {
			message := &registry.Messages[index]
			if message.ID == args[0] && (message.Status == "uncertain" || (message.Status == "queued" && args[1] == "cancelled")) {
				message.Status = args[1]
				if args[1] == "submitted" {
					registry.Agents[message.ToBlock].Awaiting = true
				}
				return registry.Save()
			}
		}
		return fmt.Errorf("no matching pending message")
	}
	id := os.Getenv("REX_BLOCK")
	agent := registry.Agents[id]
	if agent == nil {
		return fmt.Errorf("run inside a managed pane")
	}
	if agent.Released || agent.Block != id {
		return fmt.Errorf("inactive pane")
	}
	if command == "receive" {
		message := registry.Pending(id)
		if message == nil {
			return nil
		}
		if message.Status != "queued" {
			return fmt.Errorf("uncertain message %s", message.ID)
		}
		if err := encoder.Encode(message); err != nil {
			return err
		}
		message.Status = "submitted"
	} else if command != "ready" {
		phase := map[string]string{"accept": "accepted", "progress": "working", "blocked": "blocked", "complete": "completed", "fail": "failed"}[command]
		if err := registry.FinishTurn(agent, phase, strings.TrimSpace(strings.Join(args, " "))); err != nil {
			return err
		}
	}
	agent.Awaiting = false
	return registry.Save()
}
func cmdStatus(manager *mailbox.Manager, args []string) {
	flags := flag.NewFlagSet("status", flag.ExitOnError)
	asJSON := flags.Bool("json", false, "JSON")
	session := flags.String("session", "", "session ID")
	parseFlags(flags, args)
	registry, err := state.Open(manager.Paths.StateDir)
	if err != nil {
		fatal(err)
	}
	registry.Close()
	type row struct {
		*state.Agent
		Status  rex.ProgramStatus
		Pending bool
	}
	rows := []row{}
	for _, agent := range registry.Agents {
		if agent.Released || (*session != "" && agent.Session != *session) {
			continue
		}
		block, err := manager.Client.GetBlock(agent.Block)
		status := rex.ProgramStatus("unavailable")
		if err == nil && agent.Matches(block) {
			status = block.ProgramStatus
		}
		rows = append(rows, row{agent, status, registry.Pending(agent.Block) != nil})
	}
	if *asJSON {
		json.NewEncoder(os.Stdout).Encode(rows)
		return
	}
	fmt.Println("TASK  AGENT  BLOCK  PHASE  REX  PENDING  RESULT")
	for _, item := range rows {
		fmt.Printf("%s  %s  %s  %s  %s  %t  %s\n", item.Task, item.Alias, item.Block, item.Phase, item.Status, item.Pending, item.Result)
	}
}
