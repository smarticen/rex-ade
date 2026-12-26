package main

import (
	"flag"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/team"
	"github.com/smarticen/rex-ade/internal/terminal"
)

func resolveTeamTarget(client rex.Client, paths config.Paths, explicitFile, scopeFlag string) (string, team.Resolved, error) {
	return resolveTeamFile(client, paths, "", explicitFile, scopeFlag)
}

func resolveTeamFile(client rex.Client, paths config.Paths, workDir, explicitFile, scopeFlag string) (string, team.Resolved, error) {
	blockID := os.Getenv("REX_BLOCK")
	var projectKey, taskID, taskTeamFile string
	if blockID != "" && client != nil {
		if cur, err := rex.Inspect(client, blockID); err == nil && cur.WindowID != "" {
			if reg, openErr := state.Snapshot(paths.StateDir); openErr != nil {
				return "", team.Resolved{}, openErr
			} else {
				if task := reg.FindTaskByWindow(cur.SessionID, cur.WindowID); task != nil && task.Status == state.TaskStatusActive {
					projectKey = task.Project
					if projectKey == "" && task.Root != "" {
						projectKey = config.ProjectKey(task.Root)
					}
					taskID = task.ID
					taskTeamFile = task.TeamFile
				}
			}
		}
	}
	// An inherited team file can belong to another task, including a
	// different task in the same project. Live Rex identity takes precedence.
	envTask := strings.TrimSpace(os.Getenv("REX_ADE_TASK"))
	envProject := strings.TrimSpace(os.Getenv("REX_ADE_PROJECT"))
	sameOrigin := (taskID == "" || envTask == "" || taskID == envTask) &&
		(projectKey == "" || envProject == "" || projectKey == envProject)
	if projectKey == "" && sameOrigin {
		projectKey = envProject
	}
	if projectKey == "" {
		dir := strings.TrimSpace(workDir)
		if dir == "" && sameOrigin {
			dir = strings.TrimSpace(os.Getenv("REX_ADE_ROOT"))
		}
		if root, err := config.ResolveProjectRoot(dir); err == nil && root != "" {
			projectKey = config.ProjectKey(root)
		}
	}
	if taskID == "" && sameOrigin {
		taskID = envTask
	}
	if taskTeamFile == "" && sameOrigin {
		taskTeamFile = strings.TrimSpace(os.Getenv("REX_ADE_TASK_TEAM_FILE"))
	}

	effExplicit := strings.TrimSpace(explicitFile)
	if sameOrigin && effExplicit == "" && strings.TrimSpace(scopeFlag) == "" {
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
	snapKey := team.SnapshotKey(paths, resolved.Path)
	return snapKey, resolved, nil
}

func cmdTeam(client rex.Client, paths config.Paths, reg *config.HarnessRegistry, args []string) {
	if err := runTeam(client, paths, reg, args); err != nil {
		fatal(err)
	}
}

func runTeam(client rex.Client, paths config.Paths, reg *config.HarnessRegistry, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: rex-ade team <path|edit|validate|member|history|undo>")
	}
	sub := args[0]
	switch sub {
	case "member":
		cmdTeamMember(client, paths, reg, args[1:])
		return nil
	case "init":
		return fmt.Errorf("use 'rex-ade team edit' or 'rex-ade team member set @role' to create a team")
	case "path", "edit", "validate", "history", "undo":
	default:
		return fmt.Errorf("unknown team subcommand %q", sub)
	}
	flags := flag.NewFlagSet("team "+sub, flag.ExitOnError)
	file := flags.String("file", "", "explicit team.md path")
	scope := flags.String("scope", "", "team scope: project|session")
	source := flags.String("block", "", "source Rex pane")
	sid := flags.String("session", "", "source Rex session")
	parseFlags(flags, args[1:])
	if flags.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	var resolved team.Resolved
	var err error
	if *source != "" {
		origin, lookupErr := resolveOrigin(client, paths, *source, *sid, "", "")
		if lookupErr != nil {
			return lookupErr
		}
		opts := team.ResolveOptions{Paths: paths, ProjectKey: config.ProjectKey(origin.Root), ExplicitFile: *file, Scope: *scope}
		if origin.Task != nil {
			if origin.Task.Project != "" {
				opts.ProjectKey = origin.Task.Project
			}
			opts.TaskID = origin.Task.ID
			opts.TaskTeamFile = origin.Task.TeamFile
		}
		resolved, err = team.Resolve(opts)
	} else {
		if *sid != "" {
			return fmt.Errorf("--session requires --block for team commands")
		}
		_, resolved, err = resolveTeamTarget(client, paths, *file, *scope)
	}
	if err != nil {
		return err
	}
	key := team.SnapshotKey(paths, resolved.Path)
	switch sub {
	case "path":
		if c := tty(os.Stdout); c != nil {
			c.line(terminal.Clean(resolved.Path))
		} else {
			fmt.Println(resolved.Path)
		}
	case "edit":
		return editTeam(resolved.Path)
	case "validate":
		return validateTeam(paths, reg, key, resolved)
	case "history":
		snaps, err := team.ListSnapshots(paths, key)
		if err != nil {
			return err
		}
		if c := tty(os.Stdout); c != nil {
			c.heading("Team history", string(resolved.Scope))
			if len(snaps) == 0 {
				c.line("  No snapshots")
			}
			for i, s := range snaps {
				c.pair("  "+c.ink(terminal.Muted, fmt.Sprint(i+1)), c.ink(terminal.Text, s))
			}
			return nil
		}
		if len(snaps) == 0 {
			fmt.Println("No snapshots recorded yet.")
		}
		for i, s := range snaps {
			fmt.Printf("%d. %s\n", i+1, s)
		}
	case "undo":
		restored, err := team.Undo(paths, key, resolved.Path)
		if err != nil {
			return err
		}
		if c := tty(os.Stdout); c != nil {
			c.notice(terminal.Good, "Restored", resolved.Path)
			c.field("Snapshot", restored)
			return nil
		}
		fmt.Printf("Restored %s from snapshot %s\n", resolved.Path, restored)
	}
	return nil
}

func editTeam(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	editor := strings.TrimSpace(os.Getenv("EDITOR"))
	if editor == "" {
		editor = "vi"
	}
	argv := []string{editor}
	if _, err := exec.LookPath(editor); err != nil {
		argv = strings.Fields(editor)
	}
	c := exec.Command(argv[0], append(argv[1:], path)...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	return c.Run()
}

func validateTeam(paths config.Paths, reg *config.HarnessRegistry, key string, resolved team.Resolved) error {
	tm, err := team.Load(resolved.Path)
	if os.IsNotExist(err) {
		return fmt.Errorf("no team at %s. Use 'rex-ade team edit' to create one", resolved.Path)
	}
	if err != nil {
		return fmt.Errorf("parse %s: %w", resolved.Path, err)
	}
	if issues := tm.Validate(reg); len(issues) > 0 {
		printTeamIssues(issues, " - ")
		return fmt.Errorf("invalid team at %s", resolved.Path)
	}
	// A successful validation contributes to undo history without rewriting
	// comments, spacing, file permissions or the Markdown body.
	if err := team.RecordSnapshot(paths, key, resolved.Path, tm); err != nil {
		return err
	}
	if c := tty(os.Stdout); c != nil {
		c.heading("Team", string(resolved.Scope))
		c.notice(terminal.Good, "Valid", resolved.Path)
		c.section("Members")
		for _, name := range slices.Sorted(maps.Keys(tm.Members)) {
			member := tm.Members[name]
			alias := "@" + name
			if name == tm.Lead {
				alias += " · lead"
			}
			c.pair("  "+terminal.PadRight(c.ink(terminal.Key, alias), 16)+"  "+c.ink(terminal.Text, member.Harness), c.ink(terminal.Subtle, member.Role))
		}
		if len(tm.Workflow) > 0 {
			c.section("Workflow")
		}
		for _, step := range tm.Workflow {
			c.line("  " + c.ink(terminal.Subtle, step.Format()))
		}
		return nil
	}
	fmt.Printf("OK  %s [%s]  @%s · %d members\n", resolved.Path, resolved.Scope, tm.Lead, len(tm.Members))
	for _, name := range slices.Sorted(maps.Keys(tm.Members)) {
		m := tm.Members[name]
		fmt.Printf("  %s %s  %s\n", taskColumn("@"+name, 14), taskColumn(m.Harness, 10), terminal.Clean(m.Role))
	}
	for _, step := range tm.Workflow {
		fmt.Println("  " + terminal.Clean(step.Format()))
	}
	return nil
}

func printTeamIssues(issues []team.ValidationIssue, prefix string) {
	c := tty(os.Stderr)
	for _, issue := range issues {
		if c != nil {
			c.notice(terminal.Bad, "Invalid", issue.String())
		} else {
			fmt.Fprintln(os.Stderr, prefix+issue.String())
		}
	}
}
