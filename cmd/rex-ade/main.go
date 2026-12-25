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
	case "manage":
		cmdManage(client, sched, paths, args)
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
		cmdTeam(client, paths, reg, args)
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
	blockID := fs.String("block", "", "Rex block ID providing session/window/cwd defaults")
	root := fs.String("root", "", "project root directory")
	teamFile := fs.String("team-file", "", "optional explicit team.md path")
	once := fs.Bool("once", false, "render once and exit")
	asJSON := fs.Bool("json", false, "output snapshot as JSON")
	noColor := fs.Bool("no-color", false, "disable ANSI colors")
	width := fs.Int("width", 0, "override output width in columns")
	height := fs.Int("height", 0, "override output height in rows")
	interval := fs.Duration("interval", 3*time.Second, "refresh polling interval")
	parseFlags(fs, args)

	block := *blockID
	if block == "" {
		block = os.Getenv("REX_BLOCK")
	}
	sid, wid := *sessionID, *windowID
	if (sid == "" || wid == "") && block != "" {
		if cur, err := client.GetBlock(block); err == nil {
			if sid == "" {
				sid = cur.SessionID
			}
			if wid == "" {
				wid = cur.WindowID
			}
		}
	}
	dir := *root
	if dir == "" {
		dir = os.Getenv("REX_ADE_ROOT")
	}
	if dir == "" && block != "" {
		if cwd, err := client.BlockCwd(block); err == nil {
			dir = cwd
		}
	}
	resolvedRoot, err := config.ResolveProjectRoot(dir)
	if err != nil {
		fatal(err)
	}
	tf := *teamFile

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
			TeamFile:  tf,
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
	fs := flag.NewFlagSet("open", flag.ExitOnError)
	blockFlag := fs.String("block", "", "Rex block ID used to resolve the working directory")
	parseFlags(fs, args)

	dir := ""
	if fs.NArg() > 0 {
		dir = fs.Arg(0)
	}
	if dir == "" {
		block := *blockFlag
		if block == "" {
			block = os.Getenv("REX_BLOCK")
		}
		if block != "" {
			if cwd, err := sched.Client.BlockCwd(block); err == nil {
				dir = cwd
			}
		}
	}
	if dir == "" {
		dir = os.Getenv("REX_ADE_ROOT")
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
	if resolved, rErr := team.Resolve(team.ResolveOptions{
		Paths:      sched.Paths,
		ProjectKey: res.Project.Key,
	}); rErr == nil {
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
			fmt.Printf("Team file   : %s (project default, not created yet; session override: %s)\n", res.TeamFile, res.TaskTeamFile)
		} else {
			fmt.Printf("Team file   : %s [%s]\n", res.TeamFile, res.TeamScope)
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

func resolveTeamTarget(client rex.Client, paths config.Paths, explicitFile, scopeFlag string) (string, team.Resolved, error) {
	return resolveTeamFile(client, paths, "", explicitFile, scopeFlag)
}

func resolveTeamFile(client rex.Client, paths config.Paths, workDir, explicitFile, scopeFlag string) (string, team.Resolved, error) {
	var projectKey, taskID, taskTeamFile string
	if blockID := os.Getenv("REX_BLOCK"); blockID != "" && client != nil {
		if cur, err := client.GetBlock(blockID); err == nil && cur.WindowID != "" {
			if reg, openErr := state.Open(paths.StateDir); openErr == nil {
				if task := reg.FindTaskByWindow(cur.SessionID, cur.WindowID); task != nil {
					projectKey = task.Project
					if projectKey == "" && task.Root != "" {
						projectKey = config.ProjectKey(task.Root)
					}
					taskID = task.ID
					taskTeamFile = task.TeamFile
				}
				reg.Close()
			}
		}
	}
	if projectKey == "" {
		projectKey = strings.TrimSpace(os.Getenv("REX_ADE_PROJECT"))
	}
	if projectKey == "" {
		dir := strings.TrimSpace(workDir)
		if dir == "" {
			dir = strings.TrimSpace(os.Getenv("REX_ADE_ROOT"))
		}
		if root, err := config.ResolveProjectRoot(dir); err == nil && root != "" {
			projectKey = config.ProjectKey(root)
		}
	}
	if taskID == "" {
		taskID = strings.TrimSpace(os.Getenv("REX_ADE_TASK"))
	}
	if taskTeamFile == "" {
		taskTeamFile = strings.TrimSpace(os.Getenv("REX_ADE_TASK_TEAM_FILE"))
	}

	effExplicit := strings.TrimSpace(explicitFile)
	if effExplicit == "" && strings.TrimSpace(scopeFlag) == "" {
		if envTF := strings.TrimSpace(os.Getenv("REX_ADE_TEAM_FILE")); envTF != "" {
			stdProject := ""
			if projectKey != "" {
				stdProject = paths.ProjectTeamFilePath(projectKey)
			}
			envProject := strings.TrimSpace(os.Getenv("REX_ADE_PROJECT_TEAM_FILE"))
			stdSession := taskTeamFile
			if stdSession == "" && projectKey != "" && taskID != "" {
				stdSession = paths.TaskTeamFilePath(projectKey, taskID)
			}
			cleanEnv := filepath.Clean(envTF)
			isStdProject := (stdProject != "" && cleanEnv == filepath.Clean(stdProject)) || (envProject != "" && cleanEnv == filepath.Clean(envProject))
			isStdSession := stdSession != "" && cleanEnv == filepath.Clean(stdSession)
			if !isStdProject && !isStdSession {
				effExplicit = envTF
			}
		}
	}

	resolved, err := team.Resolve(team.ResolveOptions{
		Paths:        paths,
		ProjectKey:   projectKey,
		TaskID:       taskID,
		TaskTeamFile: taskTeamFile,
		ExplicitFile: effExplicit,
		Scope:        scopeFlag,
	})
	if err != nil {
		return "", team.Resolved{}, err
	}
	snapKey := config.SanitizeSlug(strings.TrimSuffix(filepath.Base(resolved.Path), ".md"))
	return snapKey, resolved, nil
}

type teamMemberSetOptions struct {
	WorkDir      string
	ExplicitFile string
	Scope        string
	LeadName     string
	Name         string
	Harness      string
	Model        string
	Reasoning    string
	Permission   string
	Lifecycle    string
	Worktree     string
	Repo         string
	Role         string
	Readonly     bool
}

func applyTeamMemberSet(client rex.Client, paths config.Paths, reg *config.HarnessRegistry, opts teamMemberSetOptions) (team.Resolved, []team.ValidationIssue, error) {
	key, resolved, err := resolveTeamFile(client, paths, opts.WorkDir, opts.ExplicitFile, opts.Scope)
	if err != nil {
		return team.Resolved{}, nil, err
	}
	tm, err := loadOrBootstrapTeam(resolved.Path, opts.LeadName, reg)
	if err != nil {
		return resolved, nil, err
	}
	name := strings.TrimPrefix(strings.TrimSpace(opts.Name), "@")
	m := tm.Members[name]
	m.Name = name
	if opts.Harness != "" {
		m.Harness = opts.Harness
	}
	if opts.Model != "" {
		m.Model = opts.Model
	}
	if opts.Reasoning != "" {
		m.Reasoning = opts.Reasoning
	}
	if opts.Permission != "" {
		m.Permission = opts.Permission
	}
	if opts.Lifecycle != "" {
		m.Lifecycle = opts.Lifecycle
	}
	if opts.Worktree != "" {
		m.Worktree = opts.Worktree
	}
	if opts.Repo != "" {
		m.Repo = opts.Repo
	}
	if opts.Role != "" {
		m.Role = opts.Role
	}
	if opts.Readonly {
		m.Readonly = true
	}
	tm.Members[name] = m
	if issues := tm.Validate(reg); len(issues) > 0 {
		return resolved, issues, nil
	}
	if err := team.SaveWithSnapshot(paths, key, resolved.Path, tm); err != nil {
		return resolved, nil, err
	}
	return resolved, nil, nil
}

func loadOrBootstrapTeam(file, leadName string, reg *config.HarnessRegistry) (*team.Team, error) {
	tm, err := team.Load(file)
	if err == nil {
		return tm, nil
	}
	if !os.IsNotExist(err) {
		return nil, err
	}
	leadName = strings.TrimPrefix(strings.TrimSpace(leadName), "@")
	if leadName == "" {
		leadName = "lead"
	}
	preferred := []string{"codex", "claude", "pi", "agy", "dsh", "opencode"}
	var chosen config.Harness
	found := false
	for _, name := range preferred {
		if st, chkErr := reg.CheckInstalled(name); chkErr == nil && st.Installed {
			chosen = st.Harness
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("no supported agent CLI installed locally (supported: codex, claude, agy, dsh, opencode, pi)")
	}
	return &team.Team{
		Version: 1,
		Layout: team.LayoutConfig{
			Mode:       "sidebar",
			MaxPanes:   3,
			BoardRatio: 16,
		},
		Lead: leadName,
		Members: map[string]team.Member{
			leadName: {
				Name:       leadName,
				Harness:    chosen.Name,
				Model:      "default",
				Reasoning:  chosen.DefaultReason,
				Permission: "full",
				Lifecycle:  "teammate",
				Worktree:   "inherit",
				Role:       "Primary lead & dynamic team author",
			},
		},
	}, nil
}

func cmdTeam(client rex.Client, paths config.Paths, reg *config.HarnessRegistry, args []string) {
	if len(args) == 0 {
		fatal(fmt.Errorf("usage: rex-ade team <path|edit|validate|member|history|undo>"))
	}
	sub := args[0]
	rest := args[1:]

	switch sub {
	case "init":
		fatal(fmt.Errorf("'rex-ade team init' was removed because default team templates were eliminated; author the project-level team.md (default, shared across tasks) or pass '--scope session' for a task-specific team using SKILL.md, 'rex-ade team member set @role ...', or 'rex-ade team edit'"))

	case "path":
		fs := flag.NewFlagSet("team path", flag.ExitOnError)
		fileFlag := fs.String("file", "", "explicit team.md path")
		scopeFlag := fs.String("scope", "", "team scope: project|session")
		parseFlags(fs, rest)
		_, resolved, err := resolveTeamTarget(client, paths, *fileFlag, *scopeFlag)
		if err != nil {
			fatal(err)
		}
		fmt.Println(resolved.Path)

	case "edit":
		fs := flag.NewFlagSet("team edit", flag.ExitOnError)
		fileFlag := fs.String("file", "", "explicit team.md path")
		scopeFlag := fs.String("scope", "", "team scope: project|session")
		parseFlags(fs, rest)
		_, resolved, err := resolveTeamTarget(client, paths, *fileFlag, *scopeFlag)
		if err != nil {
			fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(resolved.Path), 0o755); err != nil {
			fatal(err)
		}
		editor := os.Getenv("EDITOR")
		if editor == "" {
			editor = "vi"
		}
		c := exec.Command(editor, resolved.Path)
		c.Stdin = os.Stdin
		c.Stdout = os.Stdout
		c.Stderr = os.Stderr
		if err := c.Run(); err != nil {
			fatal(err)
		}

	case "validate":
		fs := flag.NewFlagSet("team validate", flag.ExitOnError)
		fileFlag := fs.String("file", "", "explicit team.md path")
		scopeFlag := fs.String("scope", "", "team scope: project|session")
		parseFlags(fs, rest)
		key, resolved, err := resolveTeamTarget(client, paths, *fileFlag, *scopeFlag)
		if err != nil {
			fatal(err)
		}
		tm, err := team.Load(resolved.Path)
		if err != nil {
			if os.IsNotExist(err) {
				fatal(fmt.Errorf("team.md not found at %s (scope: %s); author it with 'rex-ade team edit' or 'rex-ade team member set ...'", resolved.Path, resolved.Scope))
			}
			fatal(fmt.Errorf("parse %s: %w", resolved.Path, err))
		}
		issues := tm.Validate(reg)
		if len(issues) > 0 {
			fmt.Fprintf(os.Stderr, "Validation failed for %s:\n", resolved.Path)
			for _, iss := range issues {
				fmt.Fprintf(os.Stderr, "  - %s\n", iss.String())
			}
			os.Exit(1)
		}
		if err := team.SaveWithSnapshot(paths, key, resolved.Path, tm); err != nil {
			fatal(err)
		}
		fmt.Printf("OK: %s [%s] is valid (lead=@%s, members=%d)\n", resolved.Path, resolved.Scope, tm.Lead, len(tm.Members))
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
		switch action {
		case "set":
			fs := flag.NewFlagSet("team member set", flag.ExitOnError)
			fileFlag := fs.String("file", "", "explicit team.md path")
			scopeFlag := fs.String("scope", "", "team scope: project|session")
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

			resolved, issues, err := applyTeamMemberSet(client, paths, reg, teamMemberSetOptions{
				ExplicitFile: *fileFlag,
				Scope:        *scopeFlag,
				LeadName:     os.Getenv("REX_ADE_ROLE"),
				Name:         name,
				Harness:      *harness,
				Model:        *model,
				Reasoning:    *reasoning,
				Permission:   *permission,
				Lifecycle:    *lifecycle,
				Worktree:     *worktree,
				Repo:         *repo,
				Role:         *role,
				Readonly:     *readonly,
			})
			if err != nil {
				fatal(err)
			}
			if len(issues) > 0 {
				for _, iss := range issues {
					fmt.Fprintf(os.Stderr, "  - %s\n", iss.String())
				}
				os.Exit(1)
			}
			fmt.Printf("Updated @%s in %s [%s]\n", name, resolved.Path, resolved.Scope)
		case "rm":
			fs := flag.NewFlagSet("team member rm", flag.ExitOnError)
			fileFlag := fs.String("file", "", "explicit team.md path")
			scopeFlag := fs.String("scope", "", "team scope: project|session")
			parseFlags(fs, rest[2:])
			key, resolved, err := resolveTeamTarget(client, paths, *fileFlag, *scopeFlag)
			if err != nil {
				fatal(err)
			}
			tm, err := team.Load(resolved.Path)
			if err != nil {
				fatal(err)
			}
			if name == tm.Lead {
				fatal(fmt.Errorf("cannot remove current lead @%s", name))
			}
			delete(tm.Members, name)
			var kept []team.WorkflowStep
			for _, step := range tm.Workflow {
				if step.From == name || step.To == name {
					continue
				}
				kept = append(kept, step)
			}
			tm.Workflow = kept
			if err := team.SaveWithSnapshot(paths, key, resolved.Path, tm); err != nil {
				fatal(err)
			}
			fmt.Printf("Removed @%s from %s [%s]\n", name, resolved.Path, resolved.Scope)
		default:
			fatal(fmt.Errorf("unknown member action: %s", action))
		}

	case "history":
		fs := flag.NewFlagSet("team history", flag.ExitOnError)
		fileFlag := fs.String("file", "", "explicit team.md path")
		scopeFlag := fs.String("scope", "", "team scope: project|session")
		parseFlags(fs, rest)
		key, _, err := resolveTeamTarget(client, paths, *fileFlag, *scopeFlag)
		if err != nil {
			fatal(err)
		}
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
		fs := flag.NewFlagSet("team undo", flag.ExitOnError)
		fileFlag := fs.String("file", "", "explicit team.md path")
		scopeFlag := fs.String("scope", "", "team scope: project|session")
		parseFlags(fs, rest)
		key, resolved, err := resolveTeamTarget(client, paths, *fileFlag, *scopeFlag)
		if err != nil {
			fatal(err)
		}
		restored, err := team.Undo(paths, key, resolved.Path)
		if err != nil {
			fatal(err)
		}
		fmt.Printf("Restored %s from snapshot %s\n", resolved.Path, restored)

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
  rex-ade start [--name SLUG] [--team FILE] [--no-board] [--board-ratio N] [--keep-shell] [@role ...]  Start a task tab (reusing project team.md if present, or blank group chat; --team FILE overrides)
  rex-ade resume [task] [--here|--new-tab] [--last] [--all] [--fresh] [--all-panes] [--table]  Restore a closed task layout and agent chat sessions
  rex-ade tasks [--here] [--all] [--status active|closed|archived] [--json] [--table]  Open the floating manager or list managed tasks
  rex-ade manage [--tab tasks|projects] [--scope all|active|closed|here] [--inside]  Open the floating project/task manager in this Rex window
  rex-ade board [--team-file FILE] [--once] [--json] [--no-color]  Show live repos, tab members, and effective team.md workflow (session > project)
  rex-ade delegate @role "assignment"           Run one worker and return its report
  rex-ade open [dir]                            Open or focus project session (single-repo or multi-repo workspace)
  rex-ade task new <slug> [--worktree]          Open a task tab (reusing project team.md if present) and launch the lead agent
  rex-ade task list|show|resume|rename|archive|delete|close ...  Manage task lifecycle and layout snapshots
  rex-ade spawn @<member> [flags]               Spawn a member from the effective team.md (session override > project default) into the sidebar slot pool
  rex-ade say "message" [--steer|--queue] | chat | listen  Talk to teammates in this tab
  rex-ade send @<alias> "<msg>" [--expect-reply] [--steer|--queue]  Send (default steer on codex/claude/pi) or queue one line
  rex-ade reply <msg_id> "<msg>" [--steer|--queue]  Route reply back to the original sender
  rex-ade watch [10m]                           Run a bounded Rex event listener
  rex-ade flush --block <block_id>              Flush queued inbox messages when OSC 7501 is idle/done
  rex-ade status [--json]                       Show registered agents and live states
  rex-ade accept|progress|blocked|complete|fail [text]
  rex-ade history | inbox | ready | receive
  rex-ade resolve <message-id> submitted|cancelled
  rex-ade team <path|edit|validate|member|history|undo> [--scope project|session] [--file FILE]
  rex-ade version                               Print rex-ade version
`)
}
