package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/layout"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/team"
	"github.com/smarticen/rex-ade/internal/terminal"
)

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
	ReadonlySet  bool
}

func applyTeamMemberSet(client rex.Client, paths config.Paths, reg *config.HarnessRegistry, opts teamMemberSetOptions) (team.Resolved, []team.ValidationIssue, error) {
	key, resolved, err := resolveTeamFile(client, paths, opts.WorkDir, opts.ExplicitFile, opts.Scope)
	if err != nil {
		return team.Resolved{}, nil, err
	}
	var issues []team.ValidationIssue
	err = team.UpdateWithSnapshot(paths, key, resolved.Path, func() (*team.Team, error) {
		tm, err := loadOrBootstrapTeam(resolved.Path, opts.LeadName, reg)
		if err != nil {
			return nil, err
		}
		name := strings.TrimPrefix(strings.TrimSpace(opts.Name), "@")
		m, existing := tm.Members[name]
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
		} else if !existing && reg != nil {
			if h, ok := reg.Resolve(m.Harness); ok {
				m.Permission = h.Permission("")
			}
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
		if opts.Readonly || opts.ReadonlySet {
			m.Readonly = opts.Readonly
		}
		tm.Members[name] = m
		if issues = tm.Validate(reg); len(issues) > 0 {
			return nil, nil
		}
		return tm, nil
	})
	return resolved, issues, err
}

func removeTeamMember(paths config.Paths, key, file, name string, reg *config.HarnessRegistry) error {
	return team.UpdateWithSnapshot(paths, key, file, func() (*team.Team, error) {
		tm, err := team.Load(file)
		if err != nil {
			return nil, err
		}
		if name == tm.Lead {
			return nil, fmt.Errorf("cannot remove current lead @%s", name)
		}
		if _, ok := tm.Members[name]; !ok {
			return nil, fmt.Errorf("no member @%s in %s", name, file)
		}
		delete(tm.Members, name)
		var kept []team.WorkflowStep
		for _, step := range tm.Workflow {
			if step.From != name && step.To != name {
				kept = append(kept, step)
			}
		}
		tm.Workflow = kept
		if issues := tm.Validate(reg); len(issues) > 0 {
			return nil, fmt.Errorf("invalid team after removal: %s", issues[0].String())
		}
		return tm, nil
	})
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
	lead, err := layout.DefaultLead(reg)
	if err != nil {
		return nil, err
	}
	lead.Name = leadName
	return &team.Team{
		Version: 1, Layout: team.LayoutConfig{Mode: "sidebar", MaxPanes: 3, BoardRatio: 16},
		Lead: leadName, Members: map[string]team.Member{leadName: lead},
	}, nil
}

func cmdTeamMember(client rex.Client, paths config.Paths, reg *config.HarnessRegistry, rest []string) {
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
		permission := fs.String("permission", "", "permission level (native|readonly|auto|full|collaborate)")
		lifecycle := fs.String("lifecycle", "", "teammate|ephemeral")
		worktree := fs.String("worktree", "", "inherit|isolated")
		repo := fs.String("repo", "", "target sub-repo in multi-repo workspaces")
		role := fs.String("role", "", "role description")
		readonly := fs.Bool("readonly", false, "mark member readonly")
		parseFlags(fs, rest[2:])
		if fs.NArg() != 0 {
			fatal(fmt.Errorf("unexpected argument %q", fs.Arg(0)))
		}

		readonlySet := false
		fs.Visit(func(f *flag.Flag) {
			if f.Name == "readonly" {
				readonlySet = true
			}
		})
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
			Readonly:     *readonly, ReadonlySet: readonlySet,
		})
		if err != nil {
			fatal(err)
		}
		if len(issues) > 0 {
			printTeamIssues(issues, "  - ")
			os.Exit(1)
		}
		if c := tty(os.Stdout); c != nil {
			c.notice(terminal.Good, "Updated @"+name, resolved.Path+"  ["+string(resolved.Scope)+"]")
			return
		}
		fmt.Printf("Updated @%s in %s [%s]\n", name, resolved.Path, resolved.Scope)
	case "rm":
		fs := flag.NewFlagSet("team member rm", flag.ExitOnError)
		fileFlag := fs.String("file", "", "explicit team.md path")
		scopeFlag := fs.String("scope", "", "team scope: project|session")
		parseFlags(fs, rest[2:])
		if fs.NArg() != 0 {
			fatal(fmt.Errorf("unexpected argument %q", fs.Arg(0)))
		}
		key, resolved, err := resolveTeamTarget(client, paths, *fileFlag, *scopeFlag)
		if err != nil {
			fatal(err)
		}
		if err := removeTeamMember(paths, key, resolved.Path, name, reg); err != nil {
			fatal(err)
		}
		if c := tty(os.Stdout); c != nil {
			c.notice(terminal.Good, "Removed @"+name, resolved.Path+"  ["+string(resolved.Scope)+"]")
			return
		}
		fmt.Printf("Removed @%s from %s [%s]\n", name, resolved.Path, resolved.Scope)
	default:
		fatal(fmt.Errorf("unknown member action: %s", action))
	}

}
