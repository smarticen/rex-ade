package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/layout"
	"github.com/smarticen/rex-ade/internal/session"
	"github.com/smarticen/rex-ade/internal/state"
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
	parseFlags(fs, args)

	if err := ensureRuntimeAssets(paths); err != nil {
		fatal(err)
	}

	taskQuery := ""
	if fs.NArg() > 0 {
		taskQuery = fs.Arg(0)
	}
	if fs.NArg() > 1 {
		fatal(fmt.Errorf("usage: rex-ade resume [task] [--here|--new-tab] [--last] [--all] [--fresh] [--all-panes] [--no-board] [--keep-shell]"))
	}

	if taskQuery == "" {
		tasks, _, err := sched.ReconcileTasks(session.DiscoverOptions{})
		if err != nil {
			fatal(err)
		}
		projectRoot := ""
		if !*all {
			if dir := os.Getenv("REX_ADE_ROOT"); dir != "" {
				projectRoot, _ = config.ResolveProjectRoot(dir)
			} else {
				projectRoot, _ = config.ResolveProjectRoot("")
			}
		}
		candidates := filterResumableTasks(tasks, projectRoot, *all)
		if len(candidates) == 0 {
			if *all || projectRoot == "" {
				fatal(fmt.Errorf("no closed tasks available to resume (run 'rex-ade tasks --all' to inspect all tasks)"))
			}
			fatal(fmt.Errorf("no closed tasks for %s (run 'rex-ade resume --all' or 'rex-ade tasks --all')", filepath.Base(projectRoot)))
		}
		if len(candidates) == 1 || *last {
			taskQuery = candidates[0].ID
		} else {
			if !isStdinTTY() {
				fmt.Fprintln(os.Stderr, "Multiple closed tasks found. Pass a task name/ID or --last:")
				printTaskTable(os.Stderr, candidates)
				os.Exit(1)
			}
			selected, err := promptPickTask(os.Stdin, os.Stderr, candidates)
			if err != nil {
				fatal(err)
			}
			taskQuery = selected.ID
		}
	}

	if !*keepShell {
		ignoreHangup()
	}

	res, err := sched.ResumeTask(layout.ResumeOptions{
		TaskQuery:    taskQuery,
		CurrentBlock: os.Getenv("REX_BLOCK"),
		Here:         *here,
		NewTab:       *newTab,
		Fresh:        *fresh,
		AllPanes:     *allPanes,
		NoBoard:      *noBoard,
		KeepShell:    *keepShell,
	})
	if err != nil {
		fatal(err)
	}

	if res.AlreadyActive {
		fmt.Printf("Focused active task %s (%s) in window %s\n", res.Task.DisplayName(), res.Task.ID, res.WindowID)
		return
	}
	mode := "new tab"
	if res.InPlace {
		mode = "in-place"
	}
	fmt.Printf("Resumed task %s (%s) [%s] window=%s\n", res.Task.DisplayName(), res.Task.ID, mode, res.WindowID)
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
		fmt.Printf("  %-12s %-8s %s  %s\n", p.Alias, p.Harness, p.BlockID, status)
	}
}

func cmdTaskList(sched *layout.Scheduler, args []string) {
	fs := flag.NewFlagSet("task list", flag.ExitOnError)
	all := fs.Bool("all", false, "show tasks across all projects")
	statusFilter := fs.String("status", "", "filter by status (active|closed|archived)")
	asJSON := fs.Bool("json", false, "output as JSON")
	parseFlags(fs, args)

	tasks, rexOK, err := sched.ReconcileTasks(session.DiscoverOptions{})
	if err != nil {
		fatal(err)
	}
	projectRoot := ""
	if !*all {
		if dir := os.Getenv("REX_ADE_ROOT"); dir != "" {
			projectRoot, _ = config.ResolveProjectRoot(dir)
		} else {
			projectRoot, _ = config.ResolveProjectRoot("")
		}
	}

	var filtered []*state.Task
	wantStatus := strings.ToLower(strings.TrimSpace(*statusFilter))
	for _, t := range tasks {
		if !*all && projectRoot != "" && t.Root != projectRoot {
			continue
		}
		if wantStatus != "" && strings.ToLower(t.Status) != wantStatus {
			continue
		}
		if wantStatus == "" && !*all && t.Status == state.TaskStatusArchived {
			continue
		}
		filtered = append(filtered, t)
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(filtered)
		return
	}

	if !rexOK {
		fmt.Fprintln(os.Stderr, "(note: Rex CLI unavailable; showing cached task states)")
	}
	if len(filtered) == 0 {
		fmt.Println("No tasks found.")
		return
	}
	printTaskTable(os.Stdout, filtered)
}

func cmdTaskShow(sched *layout.Scheduler, args []string) {
	fs := flag.NewFlagSet("task show", flag.ExitOnError)
	asJSON := fs.Bool("json", false, "output as JSON")
	parseFlags(fs, args)

	if fs.NArg() != 1 {
		fatal(fmt.Errorf("usage: rex-ade task show <task> [--json]"))
	}
	if _, _, err := sched.ReconcileTasks(session.DiscoverOptions{}); err != nil {
		fatal(err)
	}
	reg, err := state.Open(sched.Paths.StateDir)
	if err != nil {
		fatal(err)
	}
	t, err := reg.FindTask(fs.Arg(0))
	if err != nil {
		reg.Close()
		fatal(err)
	}
	cp := *t
	if len(t.Panes) > 0 {
		cp.Panes = make([]state.TaskPane, len(t.Panes))
		copy(cp.Panes, t.Panes)
	}
	reg.Close()

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(cp)
		return
	}

	fmt.Printf("Task      : %s (%s)\n", cp.DisplayName(), cp.ID)
	fmt.Printf("Status    : %s\n", cp.Status)
	fmt.Printf("Project   : %s (%s)\n", filepath.Base(cp.Root), cp.Root)
	if cp.WorkDir != "" && cp.WorkDir != cp.Root {
		fmt.Printf("WorkDir   : %s\n", cp.WorkDir)
	}
	fmt.Printf("Rex       : session=%s window=%s\n", cp.SessionID, cp.WindowID)
	fmt.Printf("Layout    : board=%t (ratio=%d%%) keep_shell=%t\n", cp.Layout.ShowBoard, cp.Layout.BoardRatio, cp.Layout.KeepShell)
	fmt.Printf("Updated   : %s\n", cp.UpdatedAt.Local().Format(time.RFC3339))
	if !cp.ClosedAt.IsZero() {
		fmt.Printf("Closed    : %s\n", cp.ClosedAt.Local().Format(time.RFC3339))
	}
	if cp.ResumeCount > 0 {
		fmt.Printf("Resumed   : %d time(s), last %s\n", cp.ResumeCount, cp.ResumedAt.Local().Format(time.RFC3339))
	}
	fmt.Println("\nPanes:")
	for _, p := range cp.Panes {
		stateLabel := "alive"
		if p.Closed {
			stateLabel = "closed-earlier"
		}
		sid := p.AgentSessionID
		if sid == "" {
			sid = "-"
		}
		fmt.Printf("  %-12s %-8s %-14s model=%-18s session=%s\n", p.Alias, p.Harness, stateLabel, p.Model, sid)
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
	fmt.Printf("Renamed task %s -> %s\n", t.ID, t.DisplayName())
}

func cmdTaskArchive(sched *layout.Scheduler, args []string) {
	if len(args) != 1 {
		fatal(fmt.Errorf("usage: rex-ade task archive <task>"))
	}
	t, err := sched.ArchiveTask(args[0])
	if err != nil {
		fatal(err)
	}
	fmt.Printf("Archived task %s (%s)\n", t.DisplayName(), t.ID)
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
	fmt.Printf("Deleted task %s (%s)\n", t.DisplayName(), t.ID)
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
		out = append(out, t)
	}
	return out
}

func printTaskTable(w io.Writer, tasks []*state.Task) {
	fmt.Fprintf(w, "%-18s %-9s %-14s %-7s %-8s %s\n", "TASK", "STATUS", "PROJECT", "PANES", "SESSIONS", "UPDATED")
	for _, t := range tasks {
		linked, total := t.LinkedSessionCount()
		label := t.DisplayName()
		if len(label) > 18 {
			label = label[:17] + "…"
		}
		proj := filepath.Base(t.Root)
		if len(proj) > 14 {
			proj = proj[:13] + "…"
		}
		ts := "-"
		if !t.UpdatedAt.IsZero() {
			ts = t.UpdatedAt.Local().Format("01-02 15:04")
		}
		fmt.Fprintf(w, "%-18s %-9s %-14s %-7d %d/%-6d %s\n", label, t.Status, proj, t.ActivePaneCount(), linked, total, ts)
	}
}

func promptPickTask(in io.Reader, out io.Writer, candidates []*state.Task) (*state.Task, error) {
	fmt.Fprintln(out, "Select a task to resume:")
	for i, t := range candidates {
		linked, total := t.LinkedSessionCount()
		ts := ""
		if !t.UpdatedAt.IsZero() {
			ts = t.UpdatedAt.Local().Format("01-02 15:04")
		}
		fmt.Fprintf(out, "  [%d] %-18s %-14s panes=%d sessions=%d/%d  %s\n",
			i+1, t.DisplayName(), filepath.Base(t.Root), t.ActivePaneCount(), linked, total, ts)
	}
	fmt.Fprint(out, "Enter number [1]: ")
	reader := bufio.NewReader(in)
	line, err := reader.ReadString('\n')
	if err != nil && err != io.EOF {
		return nil, err
	}
	line = strings.TrimSpace(line)
	if line == "" {
		return candidates[0], nil
	}
	idx, err := strconv.Atoi(line)
	if err != nil || idx < 1 || idx > len(candidates) {
		return nil, fmt.Errorf("invalid selection %q", line)
	}
	return candidates[idx-1], nil
}

func isStdinTTY() bool {
	info, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

func shortID(id string) string {
	if len(id) <= 12 {
		return id
	}
	if strings.Contains(id, string(filepath.Separator)) {
		return filepath.Base(id)
	}
	return id[:8] + "…"
}
