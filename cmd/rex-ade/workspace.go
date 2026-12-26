package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/display"
	"github.com/smarticen/rex-ade/internal/layout"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/team"
	"github.com/smarticen/rex-ade/internal/terminal"
)

func cmdOpen(sched *layout.Scheduler, args []string) {
	fs := flag.NewFlagSet("open", flag.ExitOnError)
	blockFlag := fs.String("block", "", "Rex block ID used to resolve the working directory")
	parseFlags(fs, args)

	if fs.NArg() > 1 {
		fatal(fmt.Errorf("usage: rex-ade open [dir]"))
	}
	source := *blockFlag
	if source == "" && fs.NArg() == 0 {
		source = os.Getenv("REX_BLOCK")
	}
	o, err := resolveOrigin(sched.Client, sched.Paths, source, "", "", fs.Arg(0))
	if err != nil {
		fatal(err)
	}
	root := o.Root
	res, err := sched.OpenProject(root)
	if err != nil {
		fatal(err)
	}
	action := "Focused existing"
	if err := sessionFocusError(res.Session.ID, res.FocusErr); err != nil {
		warn(err.Error())
		action = "Found existing"
	}
	if res.Created {
		action = "Created"
	}
	resolved, rErr := team.Resolve(team.ResolveOptions{
		Paths:      sched.Paths,
		ProjectKey: res.Project.Key,
	})
	if c := tty(os.Stdout); c != nil {
		c.notice(terminal.Good, strings.TrimSuffix(action, " existing"), display.ProjectName(res.Project.Root, res.Session.Label))
		c.field("Session", res.Session.ID)
		c.field("Repos", strings.Join(res.Project.Repos, ", "))
		if rErr == nil {
			if resolved.Exists {
				c.field("Team", resolved.Path)
			} else {
				c.field("Team path", resolved.ProjectPath)
			}
		}
		return
	}
	fmt.Printf("%s session %s (%s)\n", action, res.Session.Label, res.Session.ID)
	if len(res.Project.Repos) > 0 {
		fmt.Printf("Repos        : %s\n", strings.Join(res.Project.Repos, ", "))
	}
	if rErr == nil {
		if resolved.Exists {
			fmt.Printf("Team file    : %s [project] (reused by default for new tasks; session override on demand)\n", resolved.Path)
		} else {
			fmt.Printf("Team file    : %s [project, not created yet] (default target once authored; session override on demand)\n", resolved.ProjectPath)
		}
	}
}

func cmdTask(sched *layout.Scheduler, paths config.Paths, args []string) {
	if len(args) == 0 {
		fatal(fmt.Errorf("usage: rex-ade task <new|list|show|resume|rename|archive|delete|close> ..."))
	}
	switch args[0] {
	case "list", "ls":
		cmdTaskList(sched, args[1:])
	case "show", "info":
		cmdTaskShow(sched, args[1:])
	case "resume":
		cmdResume(sched, paths, args[1:])
	case "rename":
		cmdTaskRename(sched, args[1:])
	case "archive":
		cmdTaskArchive(sched, args[1:])
	case "delete", "rm":
		cmdTaskDelete(sched, args[1:])
	case "new":
		fs := flag.NewFlagSet("task new", flag.ExitOnError)
		useWT := fs.Bool("worktree", false, "create an isolated git worktree for this task")
		sessionID := fs.String("session", "", "existing managed project session ID")
		dir := fs.String("dir", "", "project directory")
		parseFlags(fs, args[1:])
		if fs.NArg() != 1 {
			fatal(fmt.Errorf("usage: rex-ade task new <name> [--worktree]"))
		}
		name := fs.Arg(0)
		source := ""
		if *dir == "" {
			source = os.Getenv("REX_BLOCK")
		}
		o, err := resolveOrigin(sched.Client, paths, source, "", "", *dir)
		if err != nil {
			fatal(err)
		}
		if err := ensureRuntimeAssets(paths); err != nil {
			fatal(err)
		}
		project, err := paths.RegisterProject(o.Root)
		if err != nil {
			fatal(err)
		}
		res, err := sched.CreateTask(project, *sessionID, name, *useWT)
		if err != nil {
			fatal(err)
		}
		if issue := sessionFocusError(res.Window.SessionID, res.FocusErr); issue != nil {
			warn(issue.Error())
		}
		if c := tty(os.Stdout); c != nil {
			c.taskAction("Created", &state.Task{ID: res.TaskID, Name: name, Root: o.Root})
			c.field("Lead", res.LeadBlock.Label+"  "+res.LeadBlock.ID)
			c.field("Window", res.Window.ID)
			c.field("Work dir", res.WorkDir)
			if res.ColdStart {
				c.field("Team path", res.TeamFile)
				c.field("Optional", res.TaskTeamFile)
			} else {
				c.field("Team", res.TeamFile+"  ["+string(res.TeamScope)+"]")
			}
			return
		}
		fmt.Printf("Created task %s (%s) in tab %s with lead %s (%s)\n", res.TaskID, res.Window.Label, res.Window.ID, res.LeadBlock.Label, res.LeadBlock.ID)
		fmt.Printf("Working dir : %s\n", res.WorkDir)
		if res.ColdStart {
			fmt.Printf("Team file   : %s (project default, not created yet; session override: %s)\n", res.TeamFile, res.TaskTeamFile)
		} else {
			fmt.Printf("Team file   : %s [%s]\n", res.TeamFile, res.TeamScope)
		}
	case "close":
		if len(args) != 2 {
			fatal(fmt.Errorf("usage: rex-ade task close <task-or-window-id>"))
		}
		if err := sched.CloseTask(args[1]); err != nil {
			fatal(err)
		}
		if c := tty(os.Stdout); c != nil {
			c.notice(terminal.Good, "Closed", args[1])
			return
		}
		fmt.Printf("Closed task tab %s\n", args[1])
	default:
		fatal(fmt.Errorf("unknown task subcommand: %s", args[0]))
	}
}

func cmdSpawn(sched *layout.Scheduler, paths config.Paths, args []string) {
	fs := flag.NewFlagSet("spawn", flag.ExitOnError)
	model := fs.String("model", "", "override model from team.md")
	reasoning := fs.String("reasoning", "", "override reasoning level (low|medium|high|xhigh)")
	permission := fs.String("permission", "", "override permission level (native|readonly|auto|full|collaborate)")
	lifecycle := fs.String("lifecycle", "", "override lifecycle (teammate|ephemeral)")
	repo := fs.String("repo", "", "override target sub-repo in multi-repo workspaces")
	sessionID := fs.String("session", "", "Rex session ID")
	windowID := fs.String("window", "", "Rex window/tab ID")
	dir := fs.String("dir", "", "project directory")
	parseFlags(fs, args)

	if fs.NArg() < 1 {
		fatal(fmt.Errorf("usage: rex-ade spawn @<member> [--model ...] [--reasoning ...] [--permission ...] [--repo ...]"))
	}
	member := fs.Arg(0)
	if fs.NArg() != 1 {
		fatal(fmt.Errorf("unexpected spawn arguments"))
	}
	source := os.Getenv("REX_BLOCK")
	if *sessionID != "" && *windowID != "" {
		source = ""
	}
	o, err := resolveOrigin(sched.Client, paths, source, *sessionID, *windowID, *dir)
	if err != nil {
		fatal(err)
	}
	if o.Task == nil {
		fatal(fmt.Errorf("active task required"))
	}
	if o.Root != o.Task.Root {
		fatal(fmt.Errorf("project does not match task %s", o.Task.ID))
	}
	rec, err := paths.RegisterProject(o.Root)
	if err != nil {
		fatal(err)
	}
	res, err := sched.SpawnMember(rec, layout.SpawnOptions{
		SessionID:  o.SessionID,
		WindowID:   o.WindowID,
		WorkDir:    o.Task.WorkDir,
		TaskSlug:   o.Task.ID,
		Member:     member,
		Model:      *model,
		Reasoning:  *reasoning,
		Permission: *permission,
		Lifecycle:  *lifecycle,
		Repo:       *repo,
	})
	if err != nil {
		fatal(err)
	}
	if c := tty(os.Stdout); c != nil {
		action := "Spawned"
		if res.Reused {
			action = "Active"
		} else if res.Recycled {
			action = "Reused slot"
		}
		c.notice(terminal.Good, action+" "+res.Block.Label, res.Block.ID)
		return
	}
	if res.Reused {
		fmt.Printf("Active %s (%s)\n", res.Block.Label, res.Block.ID)
		return
	}
	fmt.Printf("Spawned %s (%s)", res.Block.Label, res.Block.ID)
	if res.Recycled {
		fmt.Printf(" [recycled idle/done slot]")
	}
	fmt.Println()
}

func cmdStart(sched *layout.Scheduler, paths config.Paths, args []string) {
	fs := flag.NewFlagSet("start", flag.ExitOnError)
	noBoard := fs.Bool("no-board", false, "skip opening the leftmost collaboration workflow pane")
	boardRatio := fs.Int("board-ratio", 0, "width percentage of leftmost workflow pane (10..45, default 16)")
	keepShell := fs.Bool("keep-shell", false, "keep the original launcher shell pane on the right")
	taskName := fs.String("name", "", "optional friendly name for this task (for resume & task list)")
	teamFile := fs.String("team", "", "optional explicit team.md file (defaults to project team.md if present, else blank group chat)")
	parseFlags(fs, args)
	if err := ensureRuntimeAssets(paths); err != nil {
		fatal(err)
	}
	root, err := config.ResolveProjectRoot("")
	if err != nil {
		fatal(err)
	}
	if !*keepShell {
		ignoreHangup()
	}
	started, err := sched.StartWithOptions(os.Getenv("REX_BLOCK"), root, fs.Args(), layout.StartOptions{
		NoBoard:    *noBoard,
		BoardRatio: *boardRatio,
		KeepShell:  *keepShell,
		TaskName:   *taskName,
		TeamFile:   *teamFile,
	})
	if c := tty(os.Stdout); c != nil {
		if err == nil && len(started) > 0 {
			title := display.TaskName(&state.Task{Name: *taskName, Root: root})
			c.heading(title, "Started")
			for _, block := range started {
				c.pair("  "+c.ink(terminal.Key, block.Label), c.ink(terminal.Subtle, block.ID))
			}
		}
	} else {
		for _, block := range started {
			fmt.Printf("%s  %s\n", block.Label, block.ID)
		}
	}
	if err != nil {
		fatal(err)
	}
}
