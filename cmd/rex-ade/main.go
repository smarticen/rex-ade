package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/smarticen/rex-ade/internal/board"
	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/layout"
	"github.com/smarticen/rex-ade/internal/mailbox"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/team"
)

var version = "dev"

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(0)
	}

	paths, err := config.DefaultPaths()
	if err != nil {
		fatal(err)
	}
	captureEnvSession(paths)
	reg, err := config.LoadHarnessRegistry(paths.HarnessesCfg, nil)
	if err != nil {
		fatal(err)
	}
	client := rex.NewCLIClient()
	sched := &layout.Scheduler{Client: client, Paths: paths, Registry: reg}
	mb := &mailbox.Manager{Client: client, Paths: paths, Registry: reg}

	cmd := os.Args[1]
	args := os.Args[2:]

	switch cmd {
	case "version", "--version", "-v":
		fmt.Println(version)
	case "setup":
		cmdSetup(paths, args)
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
		report, err := sched.Delegate(os.Getenv("REX_BLOCK"), args[0], strings.Join(args[1:], " "), func(id string) error { return exec.Command("rex", "wait", id).Run() })
		if err != nil {
			fatal(err)
		}
		fmt.Println(report)
	case "start":
		fs := flag.NewFlagSet("start", flag.ExitOnError)
		noBoard := fs.Bool("no-board", false, "skip opening the leftmost collaboration workflow pane")
		boardRatio := fs.Int("board-ratio", 0, "width percentage of leftmost workflow pane (10..45, default 16)")
		keepShell := fs.Bool("keep-shell", false, "keep the original launcher shell pane on the right")
		taskName := fs.String("name", "", "optional friendly name for this task (for resume & task list)")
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
		})
		for _, block := range started {
			fmt.Printf("%s  %s\n", block.Label, block.ID)
		}
		if err != nil {
			fatal(err)
		}
	case "resume":
		cmdResume(sched, paths, args)
	case "tasks":
		cmdTaskList(sched, args)
	case "open":
		cmdOpen(sched, args)
	case "task":
		cmdTask(sched, paths, args)
	case "spawn":
		cmdSpawn(sched, paths, args)
	case "say":
		fs := flag.NewFlagSet("say", flag.ExitOnError)
		steer := fs.Bool("steer", false, "force mid-turn steer injection while teammates are working")
		queue := fs.Bool("queue", false, "force queueing until teammates become idle/done")
		parseFlags(fs, args)
		mode, err := resolveDeliveryMode(*steer, *queue)
		if err != nil {
			fatal(err)
		}
		if err := mb.SayWithMode(os.Getenv("REX_BLOCK"), strings.Join(fs.Args(), " "), mode); err != nil {
			fatal(err)
		}
	case "chat":
		_, messages, err := mb.Room(os.Getenv("REX_BLOCK"))
		if err != nil {
			fatal(err)
		}
		for _, message := range messages {
			fmt.Printf("%s → %s  %s\n", message.FromAlias, message.ToAlias, message.Body)
		}
	case "_drain":
		if len(args) != 1 {
			fatal(fmt.Errorf("missing block"))
		}
		pending, err := mb.Drain(args[0])
		if err != nil {
			fatal(err)
		}
		if pending {
			fmt.Println("pending")
		}
	case "listen":
		message, err := mb.Listen(os.Getenv("REX_BLOCK"), 2*time.Minute)
		if err != nil {
			fatal(err)
		}
		if message.ID != "" {
			fmt.Println(mailbox.FormatWireMessage(message))
		}
	case "send":
		cmdSend(mb, args)
	case "reply":
		cmdReply(mb, args)
	case "watch":
		if err := ensureRuntimeAssets(paths); err != nil {
			fatal(err)
		}
		duration := "10m"
		if len(args) > 0 {
			duration = args[0]
		}
		binary, err := os.Executable()
		if err != nil {
			fatal(err)
		}
		watch := exec.Command("rex", "do", filepath.Join(paths.ConfigDir, "status_hook.lua"), "--all", "--for", duration, "bin="+binary)
		watch.Stderr = os.Stderr
		watch.Stdout = os.Stdout
		if err := watch.Run(); err != nil {
			fatal(err)
		}
	case "flush":
		cmdFlush(mb, args)
	case "status":
		cmdStatus(mb, args)
	case "accept", "progress", "blocked", "complete", "fail", "inbox", "resolve", "history", "ready", "receive":
		if err := manage(mb, cmd, args); err != nil {
			fatal(err)
		}
	case "team":
		cmdTeam(paths, reg, args)
	case "-h", "--help", "help":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", cmd)
		printUsage()
		os.Exit(1)
	}
}

func cmdSetup(paths config.Paths, args []string) {
	fs := flag.NewFlagSet("setup", flag.ExitOnError)
	rexConfigDir := fs.String("rex-config-dir", "", "Rex config directory (defaults to ~/.config/rex)")
	noRexConfig := fs.Bool("no-rex-config", false, "do not modify Rex init.lua or reload Rex")
	parseFlags(fs, args)

	res, err := runSetup(paths, SetupOptions{
		RexConfigDir: *rexConfigDir,
		NoRexConfig:  *noRexConfig,
	})
	if err != nil {
		fatal(err)
	}
	fmt.Printf("Installed SKILL.md     : %s\n", res.SkillFile)
	fmt.Printf("Installed status hook  : %s\n", res.StatusHookFile)
	fmt.Printf("Installed Rex plugin   : %s\n", res.PluginDir)
	if !*noRexConfig {
		if res.RexInitUpdated {
			fmt.Printf("Updated Rex init.lua   : %s\n", res.RexInitFile)
		} else {
			fmt.Printf("Rex init.lua unchanged : %s (already configured)\n", res.RexInitFile)
		}
		if res.RexReloaded {
			fmt.Println("Reloaded Rex config.")
		}
	}
}

func cmdBoard(client rex.Client, paths config.Paths, reg *config.HarnessRegistry, args []string) {
	fs := flag.NewFlagSet("board", flag.ExitOnError)
	sessionID := fs.String("session", "", "Rex session ID")
	windowID := fs.String("window", "", "Rex window/tab ID")
	root := fs.String("root", "", "project root directory")
	once := fs.Bool("once", false, "render once and exit")
	asJSON := fs.Bool("json", false, "output snapshot as JSON")
	noColor := fs.Bool("no-color", false, "disable ANSI colors")
	width := fs.Int("width", 0, "override output width in columns")
	height := fs.Int("height", 0, "override output height in rows")
	interval := fs.Duration("interval", 3*time.Second, "refresh polling interval")
	parseFlags(fs, args)

	dir := *root
	if dir == "" {
		dir = os.Getenv("REX_ADE_ROOT")
	}
	resolvedRoot, err := config.ResolveProjectRoot(dir)
	if err != nil {
		fatal(err)
	}
	sid, wid := *sessionID, *windowID
	if (sid == "" || wid == "") && os.Getenv("REX_BLOCK") != "" {
		if cur, err := client.GetBlock(os.Getenv("REX_BLOCK")); err == nil {
			if sid == "" {
				sid = cur.SessionID
			}
			if wid == "" {
				wid = cur.WindowID
			}
		}
	}
	teamFile := ""
	if *root == "" {
		teamFile = os.Getenv("REX_ADE_TEAM_FILE")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := board.Run(ctx, board.RunOptions{
		Collect: board.CollectOptions{
			Paths:     paths,
			Registry:  reg,
			Client:    client,
			Root:      resolvedRoot,
			SessionID: sid,
			WindowID:  wid,
			TeamFile:  teamFile,
			TaskSlug:  os.Getenv("REX_ADE_TASK"),
		},
		Out:      os.Stdout,
		Once:     *once,
		JSON:     *asJSON,
		NoColor:  *noColor,
		Width:    *width,
		Height:   *height,
		Interval: *interval,
	}); err != nil {
		fatal(err)
	}
}

func cmdDoctor(paths config.Paths, reg *config.HarnessRegistry, args []string) {
	fs := flag.NewFlagSet("doctor", flag.ExitOnError)
	asJSON := fs.Bool("json", false, "output as JSON")
	initCfg := fs.Bool("write-harnesses", false, "write default harnesses.toml if missing")
	parseFlags(fs, args)

	if *initCfg {
		_ = paths.EnsureDirs()
		if _, err := os.Stat(paths.HarnessesCfg); os.IsNotExist(err) {
			if err := os.WriteFile(paths.HarnessesCfg, []byte(config.DefaultHarnessesTOML()), 0o644); err != nil {
				fatal(err)
			}
			fmt.Printf("Wrote default harnesses whitelist to %s\n", paths.HarnessesCfg)
		}
	}

	statuses := reg.DetectAll()
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(statuses)
		return
	}

	fmt.Printf("Config dir : %s\n", paths.ConfigDir)
	fmt.Printf("State dir  : %s\n", paths.StateDir)
	if rexPath, err := exec.LookPath("rex"); err == nil {
		fmt.Printf("Rex CLI    : [INSTALLED] %s\n\n", rexPath)
	} else {
		fmt.Printf("Rex CLI    : [NOT FOUND] install Rex and ensure 'rex' is on PATH\n\n")
	}

	fmt.Printf("%-12s %-18s %-12s %s\n", "HARNESS", "DISPLAY NAME", "STATUS", "PATH / HINT")
	for _, st := range statuses {
		status := "NOT FOUND"
		detail := st.Harness.InstallHint
		if st.Installed {
			status = "INSTALLED"
			detail = st.BinPath
		}
		fmt.Printf("%-12s %-18s %-12s %s\n", st.Harness.Name, st.Harness.DisplayName, status, detail)
	}
}

func cmdOpen(sched *layout.Scheduler, args []string) {
	dir := ""
	if len(args) > 0 {
		dir = args[0]
	}
	root, err := config.ResolveProjectRoot(dir)
	if err != nil {
		fatal(err)
	}
	res, err := sched.OpenProject(root)
	if err != nil {
		fatal(err)
	}
	action := "Focused existing"
	if res.Created {
		action = "Created"
	}
	fmt.Printf("%s session %s (%s)\n", action, res.Session.Label, res.Session.ID)
	if len(res.Project.Repos) > 0 {
		fmt.Printf("Repos        : %s\n", strings.Join(res.Project.Repos, ", "))
	}
	teamState := "not created yet (lead agent can author on demand)"
	if res.TeamExists {
		teamState = "ready"
	}
	fmt.Printf("Local team.md: %s [%s]\n", res.Project.TeamFile, teamState)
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
		sessionID := fs.String("session", "", "target Rex session ID (defaults to project session)")
		dir := fs.String("dir", "", "project directory")
		parseFlags(fs, args[1:])
		if fs.NArg() != 1 {
			fatal(fmt.Errorf("usage: rex-ade task new <slug> [--worktree]"))
		}
		slug := fs.Arg(0)
		root, err := config.ResolveProjectRoot(*dir)
		if err != nil {
			fatal(err)
		}
		openRes, err := sched.OpenProject(root)
		if err != nil {
			fatal(err)
		}
		sid := *sessionID
		if sid == "" {
			sid = openRes.Session.ID
		}
		res, err := sched.CreateTask(openRes.Project, sid, slug, *useWT)
		if err != nil {
			fatal(err)
		}
		fmt.Printf("Created task tab %s (%s) with lead %s (%s)\n", res.Window.Label, res.Window.ID, res.LeadBlock.Label, res.LeadBlock.ID)
		fmt.Printf("Working dir : %s\n", res.WorkDir)
		if res.ColdStart {
			fmt.Printf("Team file   : %s (not created yet — lead agent has authoring skill)\n", openRes.Project.TeamFile)
		} else {
			fmt.Printf("Team file   : %s\n", openRes.Project.TeamFile)
		}
	case "close":
		if len(args) < 2 {
			fatal(fmt.Errorf("usage: rex-ade task close <task-or-window-id>"))
		}
		if err := closeTask(sched, args[1]); err != nil {
			fatal(err)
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
	permission := fs.String("permission", "", "override permission level (readonly|auto|full)")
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
	if *dir == "" {
		*dir = os.Getenv("REX_ADE_ROOT")
	}
	root, err := config.ResolveProjectRoot(*dir)
	if err != nil {
		fatal(err)
	}
	rec, err := paths.RegisterProject(root)
	if err != nil {
		fatal(err)
	}

	sid := *sessionID
	wid := *windowID
	if (sid == "" || wid == "") && os.Getenv("REX_BLOCK") != "" {
		if cur, err := sched.Client.GetBlock(os.Getenv("REX_BLOCK")); err == nil {
			if sid == "" {
				sid = cur.SessionID
			}
			if wid == "" {
				wid = cur.WindowID
			}
		}
	}

	cwd, _ := os.Getwd()
	res, err := sched.SpawnMember(rec, layout.SpawnOptions{
		SessionID:  sid,
		WindowID:   wid,
		WorkDir:    cwd,
		TaskSlug:   os.Getenv("REX_ADE_TASK"),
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
	if res.Reused {
		fmt.Printf("Active %s (%s)\n", res.Block.Label, res.Block.ID)
		return
	}
	fmt.Printf("Spawned %s (%s) -> %s", res.Block.Label, res.Block.ID, strings.Join(res.Command, " "))
	if res.Recycled {
		fmt.Printf(" [recycled idle/done slot]")
	}
	fmt.Println()
}

func resolveDeliveryMode(steer, queue bool) (string, error) {
	if steer && queue {
		return "", fmt.Errorf("cannot use --steer and --queue together")
	}
	if steer {
		return "steer", nil
	}
	if queue {
		return "queue", nil
	}
	return "", nil
}

func cmdSend(mb *mailbox.Manager, args []string) {
	fs := flag.NewFlagSet("send", flag.ExitOnError)
	messageID := fs.String("id", "", "idempotency key")
	expectReply := fs.Bool("expect-reply", false, "include reply command hint for receiver")
	steer := fs.Bool("steer", false, "force mid-turn steer injection while target is working")
	queue := fs.Bool("queue", false, "force queueing until target becomes idle/done")
	sessionID := fs.String("session", "", "Rex session ID")
	windowID := fs.String("window", "", "Rex window ID")
	parseFlags(fs, args)

	mode, err := resolveDeliveryMode(*steer, *queue)
	if err != nil {
		fatal(err)
	}
	if fs.NArg() < 2 {
		fatal(fmt.Errorf("usage: rex-ade send @<alias> \"<message>\" [--expect-reply] [--steer|--queue]"))
	}
	alias := fs.Arg(0)
	body := strings.Join(fs.Args()[1:], " ")

	fromBlock := os.Getenv("REX_BLOCK")
	fromAlias := os.Getenv("REX_ADE_ROLE")
	if fromAlias != "" && !strings.HasPrefix(fromAlias, "@") {
		fromAlias = "@" + fromAlias
	}

	sid, wid := *sessionID, *windowID
	if (sid == "" || wid == "") && fromBlock != "" {
		if cur, err := mb.Client.GetBlock(fromBlock); err == nil {
			if sid == "" {
				sid = cur.SessionID
			}
			if wid == "" {
				wid = cur.WindowID
			}
		}
	}

	target, err := mb.ResolveAlias(sid, wid, alias)
	if err != nil {
		fatal(err)
	}
	res, err := mb.Send(mailbox.Message{
		ID: *messageID, FromBlock: fromBlock,
		FromAlias:   fromAlias,
		ToBlock:     target.ID,
		ToAlias:     target.Label,
		Body:        body,
		Mode:        mode,
		ExpectReply: *expectReply,
	})
	if err != nil {
		fatal(err)
	}
	extra := ""
	if res.Steered {
		extra = " (steered)"
	}
	fmt.Printf("msg=%s status=%s%s\n", res.Message.ID, res.Reason, extra)
}

func cmdReply(mb *mailbox.Manager, args []string) {
	fs := flag.NewFlagSet("reply", flag.ExitOnError)
	steer := fs.Bool("steer", false, "force mid-turn steer injection while target is working")
	queue := fs.Bool("queue", false, "force queueing until target becomes idle/done")
	parseFlags(fs, args)

	mode, err := resolveDeliveryMode(*steer, *queue)
	if err != nil {
		fatal(err)
	}
	if fs.NArg() < 2 {
		fatal(fmt.Errorf("usage: rex-ade reply <msg_id> \"<message>\" [--steer|--queue]"))
	}
	msgID := fs.Arg(0)
	body := strings.Join(fs.Args()[1:], " ")
	fromBlock := os.Getenv("REX_BLOCK")
	fromAlias := os.Getenv("REX_ADE_ROLE")
	if fromAlias != "" && !strings.HasPrefix(fromAlias, "@") {
		fromAlias = "@" + fromAlias
	}
	res, err := mb.ReplyWithMode(msgID, fromBlock, fromAlias, body, mode)
	if err != nil {
		fatal(err)
	}
	extra := ""
	if res.Steered {
		extra = " (steered)"
	}
	fmt.Printf("reply=%s -> %s (%s)%s\n", res.Message.ID, res.Message.ToAlias, res.Reason, extra)
}

func cmdFlush(mb *mailbox.Manager, args []string) {
	fs := flag.NewFlagSet("flush", flag.ExitOnError)
	event := fs.String("event", "", "Rex state change")
	blockID := fs.String("block", "", "target Rex block ID to flush")
	parseFlags(fs, args)
	if *blockID == "" {
		*blockID = os.Getenv("REX_BLOCK")
	}
	if *blockID == "" {
		fatal(fmt.Errorf("usage: rex-ade flush --block <block_id>"))
	}
	n, err := mb.Event(*blockID, rex.ProgramStatus(*event))
	if err != nil {
		fatal(err)
	}
	if n > 0 {
		fmt.Printf("flushed %d message(s) to %s\n", n, *blockID)
	}
}

func cmdTeam(paths config.Paths, reg *config.HarnessRegistry, args []string) {
	if len(args) == 0 {
		fatal(fmt.Errorf("usage: rex-ade team <path|init|edit|validate|member|history|undo>"))
	}
	sub := args[0]
	rest := args[1:]

	resolveTeamFile := func(dir string) (string, string) {
		if envFile := os.Getenv("REX_ADE_TEAM_FILE"); envFile != "" && dir == "" {
			key := os.Getenv("REX_ADE_PROJECT")
			if key == "" {
				key = strings.TrimSuffix(strings.TrimPrefix(envFile, paths.TeamsDir+"/"), ".md")
			}
			return key, envFile
		}
		if dir == "" {
			dir = os.Getenv("REX_ADE_ROOT")
		}
		root, err := config.ResolveProjectRoot(dir)
		if err != nil {
			fatal(err)
		}
		rec, err := paths.RegisterProject(root)
		if err != nil {
			fatal(err)
		}
		return rec.Key, rec.TeamFile
	}

	switch sub {
	case "path":
		dir := ""
		if len(rest) > 0 {
			dir = rest[0]
		}
		_, file := resolveTeamFile(dir)
		fmt.Println(file)

	case "init":
		fs := flag.NewFlagSet("team init", flag.ExitOnError)
		force := fs.Bool("force", false, "overwrite existing local team.md")
		dir := fs.String("dir", "", "project directory")
		parseFlags(fs, rest)

		key, file := resolveTeamFile(*dir)
		if !*force {
			if _, err := os.Stat(file); err == nil {
				fmt.Printf("team.md already exists at %s (use --force to overwrite)\n", file)
				return
			}
		}
		tm, err := team.DefaultTeam(reg)
		if err != nil {
			fatal(err)
		}
		if err := team.SaveWithSnapshot(paths, key, file, tm); err != nil {
			fatal(err)
		}
		fmt.Printf("Initialized %s using locally installed harnesses: %s\n", file, strings.Join(reg.InstalledNames(), ", "))

	case "edit":
		dir := ""
		if len(rest) > 0 {
			dir = rest[0]
		}
		key, file := resolveTeamFile(dir)
		if _, err := os.Stat(file); os.IsNotExist(err) {
			tm, err := team.DefaultTeam(reg)
			if err != nil {
				fatal(err)
			}
			_ = team.SaveWithSnapshot(paths, key, file, tm)
		}
		editor := os.Getenv("EDITOR")
		if editor == "" {
			editor = "vi"
		}
		c := exec.Command(editor, file)
		c.Stdin = os.Stdin
		c.Stdout = os.Stdout
		c.Stderr = os.Stderr
		if err := c.Run(); err != nil {
			fatal(err)
		}

	case "validate":
		dir := ""
		if len(rest) > 0 {
			dir = rest[0]
		}
		key, file := resolveTeamFile(dir)
		tm, err := team.Load(file)
		if err != nil {
			fatal(fmt.Errorf("parse %s: %w", file, err))
		}
		issues := tm.Validate(reg)
		if len(issues) > 0 {
			fmt.Fprintf(os.Stderr, "Validation failed for %s:\n", file)
			for _, iss := range issues {
				fmt.Fprintf(os.Stderr, "  - %s\n", iss.String())
			}
			os.Exit(1)
		}
		if err := team.SaveWithSnapshot(paths, key, file, tm); err != nil {
			fatal(err)
		}
		fmt.Printf("OK: %s is valid (lead=@%s, members=%d)\n", file, tm.Lead, len(tm.Members))
		for name, m := range tm.Members {
			argv, _ := reg.BuildCommand(m.Harness, m.Model, m.Reasoning, m.Permission)
			fmt.Printf("  @%-12s -> %s\n", name, strings.Join(argv, " "))
		}
		if len(tm.Workflow) > 0 {
			fmt.Println("Workflow:")
			for _, step := range tm.Workflow {
				fmt.Printf("  - %s\n", step.Format())
			}
		}

	case "member":
		if len(rest) < 2 {
			fatal(fmt.Errorf("usage: rex-ade team member <set|rm> @<name> [flags]"))
		}
		action := rest[0]
		name := strings.TrimPrefix(rest[1], "@")
		key, file := resolveTeamFile("")
		tm, err := team.Load(file)
		if err != nil {
			fatal(err)
		}
		switch action {
		case "set":
			fs := flag.NewFlagSet("team member set", flag.ExitOnError)
			harness := fs.String("harness", "", "harness name (codex|claude|agy|dsh|opencode|pi)")
			model := fs.String("model", "", "model name")
			reasoning := fs.String("reasoning", "", "reasoning level (low|medium|high|xhigh)")
			permission := fs.String("permission", "", "permission level (readonly|auto|full)")
			lifecycle := fs.String("lifecycle", "", "teammate|ephemeral")
			worktree := fs.String("worktree", "", "inherit|isolated")
			repo := fs.String("repo", "", "target sub-repo in multi-repo workspaces")
			role := fs.String("role", "", "role description")
			readonly := fs.Bool("readonly", false, "mark member readonly")
			parseFlags(fs, rest[2:])

			m := tm.Members[name]
			m.Name = name
			if *harness != "" {
				m.Harness = *harness
			}
			if *model != "" {
				m.Model = *model
			}
			if *reasoning != "" {
				m.Reasoning = *reasoning
			}
			if *permission != "" {
				m.Permission = *permission
			}
			if *lifecycle != "" {
				m.Lifecycle = *lifecycle
			}
			if *worktree != "" {
				m.Worktree = *worktree
			}
			if *repo != "" {
				m.Repo = *repo
			}
			if *role != "" {
				m.Role = *role
			}
			if *readonly {
				m.Readonly = true
			}
			tm.Members[name] = m
			if issues := tm.Validate(reg); len(issues) > 0 {
				for _, iss := range issues {
					fmt.Fprintf(os.Stderr, "  - %s\n", iss.String())
				}
				os.Exit(1)
			}
			if err := team.SaveWithSnapshot(paths, key, file, tm); err != nil {
				fatal(err)
			}
			fmt.Printf("Updated @%s in %s\n", name, file)
		case "rm":
			if name == tm.Lead {
				fatal(fmt.Errorf("cannot remove current lead @%s", name))
			}
			delete(tm.Members, name)
			if err := team.SaveWithSnapshot(paths, key, file, tm); err != nil {
				fatal(err)
			}
			fmt.Printf("Removed @%s from %s\n", name, file)
		default:
			fatal(fmt.Errorf("unknown member action: %s", action))
		}

	case "history":
		key, _ := resolveTeamFile("")
		snaps, err := team.ListSnapshots(paths, key)
		if err != nil {
			fatal(err)
		}
		if len(snaps) == 0 {
			fmt.Println("No snapshots recorded yet.")
			return
		}
		for i, s := range snaps {
			fmt.Printf("%d. %s\n", i+1, s)
		}

	case "undo":
		key, file := resolveTeamFile("")
		restored, err := team.Undo(paths, key, file)
		if err != nil {
			fatal(err)
		}
		fmt.Printf("Restored %s from snapshot %s\n", file, restored)

	default:
		fatal(fmt.Errorf("unknown team subcommand: %s", sub))
	}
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
	fmt.Fprintf(os.Stderr, "rex-ade error: %v\n", err)
	os.Exit(1)
}

func printUsage() {
	fmt.Print(`rex-ade — Explicit, zero-daemon Agentic Development Environment for Rex

Usage:
  rex-ade setup [--rex-config-dir DIR] [--no-rex-config]  Install Rex plugin, hook, and SKILL.md
  rex-ade doctor [--write-harnesses] [--json]   Detect locally installed agent CLIs (codex, claude, agy, dsh, opencode, pi)
  rex-ade start [--name SLUG] [--no-board] [--board-ratio N] [--keep-shell] [@role ...]  Start the workflow sidebar and lead in this Rex tab
  rex-ade resume [task] [--here|--new-tab] [--last] [--all] [--fresh] [--all-panes]  Restore a closed task layout and agent chat sessions
  rex-ade tasks [--all] [--status active|closed|archived] [--json]  List managed tasks and session bindings
  rex-ade board [--once] [--json] [--no-color]  Show live repos, tab members, and team.md workflow
  rex-ade delegate @role "assignment"           Run one worker and return its report
  rex-ade open [dir]                            Open or focus project session (single-repo or multi-repo workspace)
  rex-ade task new <slug> [--worktree]          Open a task tab and launch the lead agent (works even without team.md)
  rex-ade task list|show|resume|rename|archive|delete|close ...  Manage task lifecycle and layout snapshots
  rex-ade spawn @<member> [flags]               Spawn a member into the sidebar slot pool (reusing completed ephemeral slots)
  rex-ade say "message" [--steer|--queue] | chat | listen  Talk to teammates in this tab
  rex-ade send @<alias> "<msg>" [--expect-reply] [--steer|--queue]  Send (default steer on codex/claude/pi) or queue one line
  rex-ade reply <msg_id> "<msg>" [--steer|--queue]  Route reply back to the original sender
  rex-ade watch [10m]                           Run a bounded Rex event listener
  rex-ade flush --block <block_id>              Flush queued inbox messages when OSC 7501 is idle/done
  rex-ade status [--json]                       Show registered agents and live states
  rex-ade accept|progress|blocked|complete|fail [text]
  rex-ade history | inbox | ready | receive
  rex-ade resolve <message-id> submitted|cancelled
  rex-ade team <path|init|edit|validate|member|history|undo>
  rex-ade version                               Print rex-ade version
`)
}
