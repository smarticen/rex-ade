package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/layout"
	"github.com/smarticen/rex-ade/internal/session"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/team"
	"github.com/smarticen/rex-ade/internal/terminal"
	"github.com/smarticen/rex-ade/internal/tui"
)

func cmdResume(sched *layout.Scheduler, paths config.Paths, args []string) {
	fs := flag.NewFlagSet("resume", flag.ExitOnError)
	here := fs.Bool("here", false, "restore in-place inside the current Rex tab")
	newTab := fs.Bool("new-tab", false, "restore into a new tab in the project's Rex session")
	last := fs.Bool("last", false, "resume the most recently closed task without prompting")
	all := fs.Bool("all", false, "consider tasks across all projects when selecting")
	fresh := fs.Bool("fresh", false, "restore layout without resuming agent chat sessions")
	allPanes := fs.Bool("all-panes", false, "also restore panes that were closed individually before tab close")
	noBoard := fs.Bool("no-board", false, "skip opening the leftmost workflow board pane")
	keepShell := fs.Bool("keep-shell", false, "keep the original launcher shell pane on the right when restoring in-place")
	table := fs.Bool("table", false, "use the inline task picker instead of opening the floating manager")
	parseFlags(fs, args)

	if err := ensureRuntimeAssets(paths); err != nil {
		fatal(err)
	}

	taskQuery := ""
	expectedStatus := ""
	if fs.NArg() > 0 {
		taskQuery = fs.Arg(0)
	}
	if fs.NArg() > 1 || *last && taskQuery != "" || *here && *newTab {
		fatal(fmt.Errorf("usage: rex-ade resume [task] [--here|--new-tab] [--last] [--all] [--fresh] [--all-panes] [--no-board] [--keep-shell] [--table]"))
	}

	if taskQuery == "" && !*last && !*here && !*newTab && !*fresh && !*allPanes && !*noBoard && !*keepShell && !*table {
		scope := "closed"
		if *all {
			scope = "all"
		}
		if maybeOpenManager(sched, manageOptions{Tab: "tasks", Scope: scope}) {
			return
		}
	}

	if taskQuery == "" {
		restore := tui.RestoreOptions{Fresh: *fresh, AllPanes: *allPanes, NoBoard: *noBoard, KeepShell: *keepShell}
		tasks, _, err := sched.ReconcileTasks(session.DiscoverOptions{})
		if err != nil {
			fatal(err)
		}
		projectRoot := ""
		if dir := os.Getenv("REX_ADE_ROOT"); dir != "" {
			projectRoot, _ = config.ResolveProjectRoot(dir)
		} else {
			projectRoot, _ = config.ResolveProjectRoot("")
		}

		if *last {
			candidates := filterResumableTasks(tasks, projectRoot, *all)
			if len(candidates) == 0 {
				if *all || projectRoot == "" {
					fatal(fmt.Errorf("no closed tasks available to resume (run 'rex-ade tasks --all' to inspect all tasks)"))
				}
				if otherClosed := len(filterResumableTasks(tasks, "", true)); otherClosed > 0 {
					fatal(fmt.Errorf("no closed tasks for %s (%d closed task(s) in other projects — run 'rex-ade resume --all' or 'rex-ade tasks')", filepath.Base(projectRoot), otherClosed))
				}
				fatal(fmt.Errorf("no closed tasks for %s (run 'rex-ade resume --all' or 'rex-ade tasks --all')", filepath.Base(projectRoot)))
			}
			taskQuery, expectedStatus = state.ExactTask(candidates[0].ID), state.TaskStatusClosed
		} else if !tui.IsTerminal(os.Stdin) || !tui.IsTerminal(os.Stdout) {
			candidates := filterResumableTasks(tasks, projectRoot, *all)
			if len(candidates) == 0 {
				fatal(fmt.Errorf("no closed tasks available to resume (run 'rex-ade tasks' to inspect all tasks)"))
			}
			if len(candidates) == 1 {
				taskQuery, expectedStatus = state.ExactTask(candidates[0].ID), state.TaskStatusClosed
			} else {
				if c := tty(os.Stderr); c != nil {
					c.tasks(candidates, tasks, restore)
					c.notice(terminal.Key, "Resume", "rex-ade resume <task> or --last")
				} else {
					fmt.Fprintln(os.Stderr, "Multiple closed tasks found. Pass a task name/ID or --last:")
					writeTaskTable(os.Stderr, candidates, restore)
				}
				os.Exit(1)
			}
		} else {
			if len(tasks) == 0 {
				fatal(fmt.Errorf("no tasks recorded yet (start one with 'rex-ade start')"))
			}
			initialScope := tui.ScopeClosed
			if *all {
				initialScope = tui.ScopeAll
			}
			pickRes, pickErr := tui.RunTaskPicker(tui.PickerOptions{
				Restore:      restore,
				Tasks:        tasks,
				Paths:        paths,
				ProjectRoot:  projectRoot,
				InitialScope: initialScope,
				OnRename: func(taskID, newName string) (*state.Task, error) {
					return sched.RenameTask(state.ExactTask(taskID), newName)
				},
				OnArchive: func(taskID string) (*state.Task, error) {
					return sched.ArchiveTask(state.ExactTask(taskID))
				},
				OnDelete: func(taskID string) error {
					_, err := sched.DeleteTask(state.ExactTask(taskID), false)
					return err
				},
			})
			if pickErr != nil {
				fatal(pickErr)
			}
			if pickRes.Action == tui.ActionCancel {
				return
			}
			*fresh = pickRes.Action == tui.ActionResumeFresh
			taskQuery = state.ExactTask(pickRes.TaskID)
			expectedStatus = pickRes.TaskStatus
		}
	}

	if !*keepShell {
		ignoreHangup()
	}

	res, err := sched.ResumeTask(layout.ResumeOptions{
		TaskQuery:      taskQuery,
		ExpectedStatus: expectedStatus,
		CurrentBlock:   os.Getenv("REX_BLOCK"),
		Here:           *here,
		NewTab:         *newTab,
		Fresh:          *fresh,
		AllPanes:       *allPanes,
		NoBoard:        *noBoard,
		KeepShell:      *keepShell,
	})
	if err != nil {
		fatal(err)
	}

	if issue := sessionFocusError(res.SessionID, res.FocusErr); issue != nil {
		warn(issue.Error())
		if res.AlreadyActive {
			return
		}
	}
	if c := tty(os.Stdout); c != nil {
		c.resumed(res)
		return
	}
	if res.AlreadyActive {
		fmt.Printf("Focused active task %s (%s) in window %s\n", terminal.Clean(res.Task.DisplayName()), terminal.Clean(res.Task.ID), terminal.Clean(res.WindowID))
		return
	}
	mode := "new tab"
	if res.InPlace {
		mode = "in-place"
	}
	fmt.Printf("Resumed task %s (%s) [%s] window=%s\n", terminal.Clean(res.Task.DisplayName()), terminal.Clean(res.Task.ID), mode, terminal.Clean(res.WindowID))
	if res.BoardBlockID != "" {
		fmt.Printf("  workflow  %s\n", res.BoardBlockID)
	}
	for _, p := range res.Panes {
		status := "fresh"
		if p.ResumedChat {
			status = "resumed session=" + shortID(p.AgentSessionID)
		} else if p.FallbackReason != "" {
			status = "fresh (" + p.FallbackReason + ")"
		}
		fmt.Printf("  %-12s %-8s %s  %s\n", terminal.Clean(p.Alias), terminal.Clean(p.Harness), terminal.Clean(p.BlockID), terminal.Clean(status))
	}
}

func cmdTaskList(sched *layout.Scheduler, args []string) {
	fs := flag.NewFlagSet("task list", flag.ExitOnError)
	here := fs.Bool("here", false, "only show tasks for the current project directory")
	all := fs.Bool("all", false, "include archived tasks (and all projects)")
	statusFilter := fs.String("status", "", "filter by status (active|closed|archived)")
	asJSON := fs.Bool("json", false, "output as JSON")
	table := fs.Bool("table", false, "print the table instead of opening the floating manager")
	parseFlags(fs, args)

	if fs.NArg() > 0 {
		if fs.NArg() == 1 && (fs.Arg(0) == "list" || fs.Arg(0) == "ls") {
			// Accept `rex-ade tasks list` / `rex-ade tasks ls` cleanly.
		} else {
			fatal(fmt.Errorf("usage: rex-ade tasks [--here] [--all] [--status active|closed|archived] [--json] [--table]"))
		}
	}

	switch strings.ToLower(strings.TrimSpace(*statusFilter)) {
	case "", state.TaskStatusActive, state.TaskStatusClosed, state.TaskStatusArchived:
	default:
		fatal(fmt.Errorf("unknown task status %q", *statusFilter))
	}
	if !*asJSON && !*table {
		scope, ok := managerScopeForTaskList(*statusFilter, *here, *all)
		if ok && maybeOpenManager(sched, manageOptions{Tab: "tasks", Scope: scope}) {
			return
		}
	}

	tasks, rexOK, err := sched.ReconcileTasks(session.DiscoverOptions{})
	if err != nil {
		fatal(err)
	}
	projectRoot := ""
	if *here && !*all {
		if dir := os.Getenv("REX_ADE_ROOT"); dir != "" {
			projectRoot, _ = config.ResolveProjectRoot(dir)
		} else {
			projectRoot, _ = config.ResolveProjectRoot("")
		}
	}

	filtered := filterTaskList(tasks, projectRoot, *here, *all, *statusFilter)

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(filtered); err != nil {
			fatal(err)
		}
		return
	}

	if !rexOK {
		if c := tty(os.Stderr); c != nil {
			c.notice(terminal.Warn, "Rex offline", "Showing cached task states")
		} else {
			fmt.Fprintln(os.Stderr, "(note: Rex CLI unavailable; showing cached task states)")
		}
	}
	if c := tty(os.Stdout); c != nil {
		if len(filtered) > 0 {
			c.tasks(filtered, tasks, tui.RestoreOptions{})
		} else {
			c.heading("Tasks", "")
			if len(tasks) == 0 {
				c.notice(terminal.Key, "No tasks", "rex-ade start")
			} else {
				c.notice(terminal.Key, "No matches", "rex-ade tasks --all")
			}
		}
		return
	}
	if len(filtered) == 0 {
		if *here && !*all && projectRoot != "" {
			if otherCount := len(filterTaskList(tasks, "", false, false, *statusFilter)); otherCount > 0 {
				fmt.Printf("No tasks found for %s (%d task(s) in other projects — run 'rex-ade tasks').\n", filepath.Base(projectRoot), otherCount)
				return
			}
		} else if !*all {
			if archivedCount := len(filterTaskList(tasks, projectRoot, *here, true, state.TaskStatusArchived)); archivedCount > 0 {
				fmt.Printf("No active or closed tasks found (%d archived — run 'rex-ade tasks --all').\n", archivedCount)
				return
			}
		}
		fmt.Println("No tasks found.")
		return
	}
	printTaskTable(os.Stdout, filtered)
}

func filterTaskList(tasks []*state.Task, projectRoot string, here, all bool, statusFilter string) []*state.Task {
	filtered := make([]*state.Task, 0, len(tasks))
	wantStatus := strings.ToLower(strings.TrimSpace(statusFilter))
	for _, t := range tasks {
		if t == nil {
			continue
		}
		if here && !all && projectRoot != "" && t.Root != projectRoot {
			continue
		}
		if wantStatus != "" && strings.ToLower(t.Status) != wantStatus {
			continue
		}
		if wantStatus == "" && !all && t.Status == state.TaskStatusArchived {
			continue
		}
		filtered = append(filtered, t)
	}
	return filtered
}

// managerScopeForTaskList maps task-list filters onto a manager scope only when
// the mapping is lossless; callers fall back to the table otherwise.
func managerScopeForTaskList(statusFilter string, here, all bool) (string, bool) {
	status := strings.ToLower(strings.TrimSpace(statusFilter))
	hereOnly := here && !all
	switch status {
	case "":
		if hereOnly {
			return "here", true
		}
		return "all", true
	case "active", "closed":
		if hereOnly {
			return "", false
		}
		return status, true
	default:
		return "", false
	}
}

func cmdTaskShow(sched *layout.Scheduler, args []string) {
	fs := flag.NewFlagSet("task show", flag.ExitOnError)
	asJSON := fs.Bool("json", false, "output as JSON")
	parseFlags(fs, args)

	if fs.NArg() != 1 {
		fatal(fmt.Errorf("usage: rex-ade task show <task> [--json]"))
	}
	task, online, err := sched.InspectTask(fs.Arg(0), session.DiscoverOptions{})
	if err != nil {
		fatal(err)
	}
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(task); err != nil {
			fatal(err)
		}
		return
	}

	if !online && task.Status == state.TaskStatusActive {
		warn("Rex unavailable, showing cached task state")
	}
	projectKey := task.Project
	if projectKey == "" && task.Root != "" {
		projectKey = config.ProjectKey(task.Root)
	}
	resolved, rErr := team.Resolve(team.ResolveOptions{
		Paths:        sched.Paths,
		ProjectKey:   projectKey,
		TaskID:       task.ID,
		TaskTeamFile: task.TeamFile,
	})
	if c := tty(os.Stdout); c != nil {
		c.taskInfo(task, online, resolved)
		return
	}
	fmt.Printf("Task      : %s (%s)\n", terminal.Clean(task.DisplayName()), terminal.Clean(task.ID))
	fmt.Printf("Status    : %s\n", task.Status)
	fmt.Printf("Project   : %s (%s)\n", terminal.Clean(filepath.Base(task.Root)), terminal.Clean(task.Root))
	if task.WorkDir != "" && task.WorkDir != task.Root {
		fmt.Printf("WorkDir   : %s\n", terminal.Clean(task.WorkDir))
	}
	fmt.Printf("Rex       : session=%s window=%s\n", terminal.Clean(task.SessionID), terminal.Clean(task.WindowID))
	if rErr == nil && resolved.Path != "" {
		teamState := "blank"
		if resolved.Exists {
			teamState = string(resolved.Scope)
		}
		fmt.Printf("TeamFile  : %s [%s]\n", terminal.Clean(resolved.Path), teamState)
		if resolved.SessionPath != "" && resolved.SessionPath != resolved.Path {
			fmt.Printf("SessionTF : %s [not created]\n", terminal.Clean(resolved.SessionPath))
		}
	}
	fmt.Printf("Layout    : board=%t (ratio=%d%%) keep_shell=%t\n", task.Layout.ShowBoard, task.Layout.BoardRatio, task.Layout.KeepShell)
	fmt.Printf("Updated   : %s\n", task.UpdatedAt.Local().Format(time.RFC3339))
	if !task.ClosedAt.IsZero() {
		fmt.Printf("Closed    : %s\n", task.ClosedAt.Local().Format(time.RFC3339))
	}
	if task.ResumeCount > 0 {
		fmt.Printf("Resumed   : %d time(s), last %s\n", task.ResumeCount, task.ResumedAt.Local().Format(time.RFC3339))
	}
	fmt.Println("\nPanes:")
	for _, p := range task.Panes {
		stateLabel := "alive"
		if task.Status != state.TaskStatusActive {
			stateLabel = "saved"
		}
		if !online && task.Status == state.TaskStatusActive {
			stateLabel = "cached"
		}
		if p.Closed {
			stateLabel = "closed-earlier"
		}
		sid := p.AgentSessionID
		if sid == "" {
			sid = "-"
		}
		fmt.Printf("  %-12s %-8s %-14s model=%-18s session=%s\n", terminal.Clean(p.Alias), terminal.Clean(p.Harness), stateLabel, terminal.Clean(p.Model), terminal.Clean(sid))
	}
}

func cmdTaskRename(sched *layout.Scheduler, args []string) {
	if len(args) < 2 {
		fatal(fmt.Errorf("usage: rex-ade task rename <task> <new-name>"))
	}
	t, err := sched.RenameTask(args[0], strings.Join(args[1:], " "))
	if err != nil {
		fatal(err)
	}
	if c := tty(os.Stdout); c != nil {
		c.taskAction("Renamed", t)
		return
	}
	fmt.Printf("Renamed task %s -> %s\n", terminal.Clean(t.ID), terminal.Clean(t.DisplayName()))
}

func cmdTaskArchive(sched *layout.Scheduler, args []string) {
	if len(args) != 1 {
		fatal(fmt.Errorf("usage: rex-ade task archive <task>"))
	}
	t, err := sched.ArchiveTask(args[0])
	if err != nil {
		fatal(err)
	}
	if c := tty(os.Stdout); c != nil {
		c.taskAction("Archived", t)
		return
	}
	fmt.Printf("Archived task %s (%s)\n", terminal.Clean(t.DisplayName()), terminal.Clean(t.ID))
}

func cmdTaskDelete(sched *layout.Scheduler, args []string) {
	fs := flag.NewFlagSet("task delete", flag.ExitOnError)
	force := fs.Bool("force", false, "delete even if task is marked active")
	parseFlags(fs, args)
	if fs.NArg() != 1 {
		fatal(fmt.Errorf("usage: rex-ade task delete <task> [--force]"))
	}
	t, err := sched.DeleteTask(fs.Arg(0), *force)
	if err != nil {
		fatal(err)
	}
	if c := tty(os.Stdout); c != nil {
		c.taskAction("Deleted", t)
		return
	}
	fmt.Printf("Deleted task %s (%s)\n", terminal.Clean(t.DisplayName()), terminal.Clean(t.ID))
}

func filterResumableTasks(tasks []*state.Task, projectRoot string, all bool) []*state.Task {
	var out []*state.Task
	for _, t := range tasks {
		if t == nil || t.Status != state.TaskStatusClosed {
			continue
		}
		if !all && projectRoot != "" && t.Root != projectRoot {
			continue
		}
		if t.HasLead() {
			out = append(out, t)
		}
	}
	// A rename updates UpdatedAt. It must not make an older task the most
	// recently closed one. Older snapshots may have no ClosedAt timestamp.
	closed := func(t *state.Task) time.Time {
		if t.ClosedAt.IsZero() {
			return t.UpdatedAt
		}
		return t.ClosedAt
	}
	sort.SliceStable(out, func(i, j int) bool { return closed(out[i]).After(closed(out[j])) })
	return out
}

func taskColumn(value string, width int) string {
	return terminal.PadRight(terminal.Truncate(terminal.Clean(value), width), width)
}

func printTaskTable(w io.Writer, tasks []*state.Task) {
	writeTaskTable(w, tasks, tui.RestoreOptions{})
}

func writeTaskTable(w io.Writer, tasks []*state.Task, restore tui.RestoreOptions) {
	row := func(task, status, project, panes, sessions, updated string) {
		fmt.Fprintf(w, "%s %s %s %s %s %s\n", taskColumn(task, 18), taskColumn(status, 9), taskColumn(project, 14), taskColumn(panes, 7), taskColumn(sessions, 8), updated)
	}
	row("TASK", "STATUS", "PROJECT", "PANES", "SESSIONS", "UPDATED")
	for _, t := range tasks {
		panes := restore.Panes(t)
		linked := 0
		for _, pane := range panes {
			if pane.AgentSessionID != "" {
				linked++
			}
		}
		sessions := fmt.Sprintf("%d/%d", linked, len(panes))
		if restore.Fresh && t.Status != state.TaskStatusActive {
			sessions = "fresh"
		}
		ts := "-"
		if !t.UpdatedAt.IsZero() {
			ts = t.UpdatedAt.Local().Format("01-02 15:04")
		}
		row(t.DisplayName(), t.Status, filepath.Base(t.Root), strconv.Itoa(len(panes)), sessions, ts)
	}
}

func shortID(id string) string {
	if len(id) <= 12 {
		return id
	}
	if strings.Contains(id, string(filepath.Separator)) {
		return filepath.Base(id)
	}
	return terminal.Truncate(terminal.Clean(id), 9)
}
