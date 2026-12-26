package board

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/terminal"
)

func mockLookPath(bins ...string) config.LookPathFunc {
	m := map[string]bool{}
	for _, b := range bins {
		m[b] = true
	}
	return func(file string) (string, error) {
		if m[file] {
			return "/usr/local/bin/" + file, nil
		}
		return "", errors.New("not found")
	}
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestCollectMultiRepoWorkflowAndActivity(t *testing.T) {
	tmp := t.TempDir()
	paths := config.NewPaths(filepath.Join(tmp, "cfg"), filepath.Join(tmp, "state"))
	if err := paths.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	ws := filepath.Join(tmp, "commerce-platform")
	for _, sub := range []string{"backend/.git", "frontend/.git"} {
		if err := os.MkdirAll(filepath.Join(ws, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	reg, err := config.LoadHarnessRegistry("", mockLookPath("codex", "claude"))
	if err != nil {
		t.Fatal(err)
	}
	rec, err := paths.RegisterProject(ws)
	if err != nil {
		t.Fatal(err)
	}
	teamDoc := `---
version: 1
layout:
  mode: sidebar
  max_panes: 3
  board_ratio: 22
lead: architect
members:
  architect:
    harness: codex
    role: 主控架构师
  coder:
    harness: claude
    repo: backend
    role: 后端开发与单测
  reviewer:
    harness: codex
    readonly: true
    role: 并发与边界审查
workflow:
  - "user -> architect: requirements"
  - "architect -> coder: assign & scope"
  - "coder <-> reviewer: discuss & review"
  - "reviewer -> architect: verdict"
---
`
	teamFile := paths.TaskTeamFilePath(rec.Key, "checkout-v2")
	if err := os.WriteFile(teamFile, []byte(teamDoc), 0o644); err != nil {
		t.Fatal(err)
	}

	mc := rex.NewMockClient()
	ses, _ := mc.CreateSession(rec.SessionLabel, ws)
	win, leadBlk, _ := mc.CreateWindow(ses.ID, "checkout-v2", ws, nil, nil)
	_ = mc.SetBlockLabel(leadBlk.ID, "@architect")
	leadBlk.Label = "@architect"
	leadBlk.ProgramStatus = rex.StatusIdle
	mc.Blocks[leadBlk.ID] = leadBlk

	coderBlk, _ := mc.SplitBlock(rex.SplitRequest{SessionID: ses.ID, WindowID: win.ID, Label: "@coder"})
	coderBlk.ProgramStatus = rex.StatusWorking
	mc.Blocks[coderBlk.ID] = coderBlk

	store, err := state.Open(paths.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 24, 11, 45, 0, 0, time.UTC)
	store.Agents[leadBlk.ID] = &state.Agent{
		Project: rec.Key, Root: ws, Task: "checkout-v2",
		Session: ses.ID, Window: win.ID, Block: leadBlk.ID,
		Alias: "@architect", Lead: true, Lifecycle: "teammate", Harness: "codex", Phase: "ready", Updated: now,
	}
	store.Agents[coderBlk.ID] = &state.Agent{
		Project: rec.Key, Root: ws, Task: "checkout-v2",
		Session: ses.ID, Window: win.ID, Block: coderBlk.ID,
		Alias: "@coder", Lifecycle: "teammate", Harness: "claude", Phase: "working", Updated: now,
	}
	store.Messages = []state.Message{
		{ID: "g1", Group: "grp-1", FromBlock: leadBlk.ID, FromAlias: "@architect", ToBlock: coderBlk.ID, ToAlias: "@coder", Body: "sync kickoff", Status: "submitted", CreatedAt: now},
		{ID: "g2", Group: "grp-1", FromBlock: leadBlk.ID, FromAlias: "@architect", ToBlock: "other", ToAlias: "@reviewer", Body: "sync kickoff", Status: "submitted", CreatedAt: now},
		{ID: "m1", FromBlock: leadBlk.ID, FromAlias: "@architect", ToBlock: coderBlk.ID, ToAlias: "@coder", Body: "add lock test", Status: "queued", CreatedAt: now.Add(time.Second)},
	}
	if err := store.Save(); err != nil {
		store.Close()
		t.Fatal(err)
	}
	store.Close()

	snap := Collect(CollectOptions{
		Paths:     paths,
		Registry:  reg,
		Client:    mc,
		Root:      ws,
		SessionID: ses.ID,
		WindowID:  win.ID,
		TeamFile:  teamFile,
		Now:       func() time.Time { return now },
		GitBranch: func(dir string) string {
			if strings.HasSuffix(dir, "backend") {
				return "main"
			}
			return "feat/ui"
		},
	})

	if snap.TeamSource != "team.md" || snap.ActiveCount != 2 || snap.TotalCount != 2 {
		t.Fatalf("unexpected snapshot counts/source: %+v", snap)
	}
	if len(snap.Repos) != 2 || snap.Repos[0].Branch != "main" || len(snap.Repos[0].ActiveRoles) != 1 || snap.Repos[0].ActiveRoles[0] != "@coder" {
		t.Fatalf("unexpected repos: %+v", snap.Repos)
	}
	if len(snap.Members) != 2 {
		t.Fatalf("expected only active members, got %+v", snap.Members)
	}
	if snap.Members[0].Alias != "@architect" || !snap.Members[0].Active {
		t.Fatalf("expected active lead first, got %+v", snap.Members)
	}
	if snap.Members[1].Alias != "@coder" || snap.Members[1].RexStatus != rex.StatusWorking || snap.Members[1].Pending != 1 {
		t.Fatalf("unexpected coder status: %+v", snap.Members[1])
	}
	for _, m := range snap.Members {
		if m.Alias == "@reviewer" {
			t.Fatalf("expected unspawned @reviewer to be omitted, got %+v", snap.Members)
		}
	}
	if len(snap.Recent) != 2 || snap.Recent[0].To != "@all" || !snap.Recent[0].Group {
		t.Fatalf("expected deduplicated broadcast + direct msg, got %+v", snap.Recent)
	}
	if len(snap.Workflow) != 2 || snap.Workflow[0].From != "user" || snap.Workflow[0].To != "architect" || !snap.Workflow[1].Active || !snap.Workflow[1].Recent || snap.Workflow[1].To != "coder" {
		t.Fatalf("unexpected filtered workflow edges: %+v", snap.Workflow)
	}
}

func TestCollectLeadOnlyAndDynamicMember(t *testing.T) {
	tmp := t.TempDir()
	paths := config.NewPaths(filepath.Join(tmp, "cfg"), filepath.Join(tmp, "state"))
	repo := filepath.Join(tmp, "solo-repo")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	reg, _ := config.LoadHarnessRegistry("", mockLookPath("codex"))

	mc := rex.NewMockClient()
	ses, _ := mc.CreateSession("proj:solo", repo)
	win, leadBlk, _ := mc.CreateWindow(ses.ID, "tab-1", repo, nil, nil)
	_ = mc.SetBlockLabel(leadBlk.ID, "@lead")
	leadBlk.Label = "@lead"
	leadBlk.ProgramStatus = rex.StatusIdle
	mc.Blocks[leadBlk.ID] = leadBlk

	store, err := state.Open(paths.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	store.Agents[leadBlk.ID] = &state.Agent{
		Project: "solo", Root: repo, Task: "tab-1",
		Session: ses.ID, Window: win.ID, Block: leadBlk.ID,
		Alias: "@lead", Lead: true, Lifecycle: "teammate", Harness: "codex", Phase: "ready", Updated: now,
	}
	if err := store.Save(); err != nil {
		store.Close()
		t.Fatal(err)
	}
	store.Close()

	// Blank group chat tab: only @lead is active with no team.md yet.
	snap := Collect(CollectOptions{
		Paths:     paths,
		Registry:  reg,
		Client:    mc,
		Root:      repo,
		SessionID: ses.ID,
		WindowID:  win.ID,
		Now:       func() time.Time { return now },
		GitBranch: func(string) string { return "main" },
	})
	if snap.TeamSource != "blank" || snap.ActiveCount != 1 || snap.TotalCount != 1 || len(snap.Members) != 1 || snap.Members[0].Alias != "@lead" {
		t.Fatalf("expected blank tab with only @lead active, got %+v", snap)
	}
	if len(snap.Workflow) != 0 {
		t.Fatalf("expected no workflow edges on blank tab without team.md, got %+v", snap.Workflow)
	}
	rendered := Render(snap, RenderOptions{Width: 26, Height: 24, Color: false})
	if !strings.Contains(rendered, "1 active") || !strings.Contains(rendered, "No team.md") || strings.Contains(rendered, "Workflow") {
		t.Fatalf("expected one active member and no empty workflow, got:\n%s", rendered)
	}

	// Dynamically spawned custom member gets a synthesized edge from @lead.
	testerBlk, _ := mc.SplitBlock(rex.SplitRequest{SessionID: ses.ID, WindowID: win.ID, Label: "@tester"})
	store, err = state.Open(paths.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	store.Agents[testerBlk.ID] = &state.Agent{
		Project: "solo", Root: repo, Task: "tab-1",
		Session: ses.ID, Window: win.ID, Block: testerBlk.ID,
		Alias: "@tester", Lifecycle: "teammate", Harness: "codex", Phase: "working", Updated: now,
	}
	if err := store.Save(); err != nil {
		store.Close()
		t.Fatal(err)
	}
	store.Close()

	snap2 := Collect(CollectOptions{
		Paths:     paths,
		Registry:  reg,
		Client:    mc,
		Root:      repo,
		SessionID: ses.ID,
		WindowID:  win.ID,
		Now:       func() time.Time { return now },
		GitBranch: func(string) string { return "main" },
	})
	if snap2.ActiveCount != 2 || snap2.TotalCount != 2 || len(snap2.Members) != 2 {
		t.Fatalf("expected 2 active members, got %+v", snap2.Members)
	}
	foundEdge := false
	for _, e := range snap2.Workflow {
		if e.From == "lead" && e.To == "tester" && e.Active {
			foundEdge = true
		}
	}
	if !foundEdge {
		t.Fatalf("expected synthesized lead->tester edge, got %+v", snap2.Workflow)
	}
}

func TestCollectBlankAndMalformedTeam(t *testing.T) {
	tmp := t.TempDir()
	paths := config.NewPaths(filepath.Join(tmp, "cfg"), filepath.Join(tmp, "state"))
	repo := filepath.Join(tmp, "single-repo")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	reg, _ := config.LoadHarnessRegistry("", mockLookPath("codex"))

	snap := Collect(CollectOptions{
		Paths:     paths,
		Registry:  reg,
		Root:      repo,
		GitBranch: func(string) string { return "main" },
	})
	if snap.TeamSource != "blank" || len(snap.Repos) != 1 || snap.Repos[0].Branch != "main" || len(snap.Members) != 0 || snap.ActiveCount != 0 || snap.TotalCount != 0 {
		t.Fatalf("unexpected blank snapshot: %+v", snap)
	}
	rendered := Render(snap, RenderOptions{Width: 28, Height: 20, Color: false})
	if !strings.Contains(rendered, "No active panes") || !strings.Contains(rendered, "No team.md") || strings.Contains(rendered, "Workflow") {
		t.Fatalf("unexpected blank render:\n%s", rendered)
	}

	rec, _ := paths.RegisterProject(repo)
	if err := paths.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	badFile := paths.TaskTeamFilePath(rec.Key, "bad-task")
	if err := os.WriteFile(badFile, []byte("not yaml frontmatter"), 0o644); err != nil {
		t.Fatal(err)
	}
	errSnap := Collect(CollectOptions{
		Paths:     paths,
		Registry:  reg,
		Root:      repo,
		TeamFile:  badFile,
		GitBranch: func(string) string { return "main" },
	})
	if errSnap.TeamSource != "error" || errSnap.TeamError == "" || len(errSnap.Members) != 0 {
		t.Fatalf("expected error snapshot with no fabricated default members, got %+v", errSnap)
	}
}

func TestHeaderShowsProjectBeforeTaskAndPreservesNarrowTitle(t *testing.T) {
	s := Snapshot{ProjectName: "Atlas", TaskSlug: "搜索修复", Repos: []RepoInfo{{Name: "Atlas", Branch: "main"}}}
	r := RenderOptions{Width: 80, Height: 20, Color: true}
	lines := r.header(s)
	if len(lines) != 1 || !strings.Contains(terminal.StripANSI(lines[0]), "Atlas / 搜索修复") ||
		!strings.Contains(lines[0], r.style(terminal.Bold+terminal.Text, s.TaskSlug)) || !strings.Contains(lines[0], "⎇ main") {
		t.Fatalf("missing project, task or branch in %q", lines)
	}
	r.Width, r.Color = 20, false
	s.TaskSlug = "Search suggestions"
	lines = r.header(s)
	if len(lines) != 2 || !strings.Contains(lines[0], "⎇ main") || lines[1] != "  Search suggestions" {
		t.Fatalf("branch displaced the project or task in %q", lines)
	}
	s.ProjectName, s.TaskSlug = "commerce-platform", "Checkout v2"
	lines = r.header(s)
	if len(lines) != 2 || !strings.Contains(lines[0], "commerce") || lines[1] != "  Checkout v2" {
		t.Fatalf("missing parent above the task in %q", lines)
	}
	r.Height = 12
	for _, title := range []string{"Checkout v2", "Fix checkout retry", "搜索结果筛选优化"} {
		s.TaskSlug = title
		lines = r.header(s)
		if len(lines) != 1 || !strings.Contains(lines[0], title) || terminal.Width(lines[0]) > r.Width {
			t.Fatalf("short sidebar lost task %q in %q", title, lines)
		}
	}
}

func TestRenderBoundsWithCJK(t *testing.T) {
	snap := Snapshot{
		ProjectName: "费用汇总-commerce-platform",
		TaskSlug:    "very-long-task-slug-name",
		TeamSource:  "team.md",
		ActiveCount: 2,
		TotalCount:  3,
		UpdatedAt:   time.Date(2026, 12, 24, 11, 45, 2, 0, time.UTC),
		Repos: []RepoInfo{
			{Name: "backend-service", Branch: "feat/very-long-branch", ActiveRoles: []string{"@coder"}},
			{Name: "frontend-web", Branch: "main"},
		},
		Members: []MemberStatus{
			{Alias: "@architect", Lead: true, Active: true, Harness: "codex", Role: "主控架构师与任务调度者", Phase: "ready"},
			{Alias: "@coder", Active: true, Harness: "claude", Repo: "backend-service", Role: "功能实现与单元测试", Phase: "working", Pending: 2},
			{Alias: "@reviewer", Active: false, Harness: "codex", Readonly: true, Role: "代码评审与并发边界问题审计"},
		},
		Workflow: []WorkflowEdge{
			{From: "user", To: "architect", Label: "需求与验收交付", Active: true},
			{From: "architect", To: "coder", Label: "拆解分工与文件范围", Active: true, Recent: true},
			{From: "coder", To: "reviewer", Bidirectional: true, Label: "边界讨论与复核", Active: false},
		},
		Recent: []ActivityItem{
			{From: "@architect", To: "@coder", Body: "请先完成费用汇总工具正金额过滤及单元测试"},
		},
	}

	for _, dims := range [][2]int{{22, 18}, {28, 18}, {34, 30}, {48, 30}} {
		w, h := dims[0], dims[1]
		out := Render(snap, RenderOptions{Width: w, Height: h, Color: true})
		lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
		if len(lines) > h {
			t.Fatalf("width=%d height=%d produced %d lines:\n%s", w, h, len(lines), out)
		}
		for i, line := range lines {
			dw := terminal.Width(line)
			if dw > w {
				t.Fatalf("width=%d line %d exceeds width (%d > %d): %q", w, i+1, dw, w, terminal.StripANSI(line))
			}
		}
	}
}

func TestRunOnceJSONAndLiveWatch(t *testing.T) {
	tmp := t.TempDir()
	paths := config.NewPaths(filepath.Join(tmp, "cfg"), filepath.Join(tmp, "state"))
	repo := filepath.Join(tmp, "demo")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	rec, err := paths.RegisterProject(repo)
	if err != nil {
		t.Fatal(err)
	}
	teamFile := paths.TaskTeamFilePath(rec.Key, "live-watch")
	reg, _ := config.LoadHarnessRegistry("", mockLookPath("codex"))

	var jsonBuf bytes.Buffer
	if err := Run(context.Background(), RunOptions{
		Collect: CollectOptions{Paths: paths, Registry: reg, Root: repo, TeamFile: teamFile, GitBranch: func(string) string { return "main" }},
		Out:     &jsonBuf,
		Once:    true,
		JSON:    true,
	}); err != nil {
		t.Fatal(err)
	}
	var parsed Snapshot
	if err := json.Unmarshal(jsonBuf.Bytes(), &parsed); err != nil {
		t.Fatalf("invalid JSON output: %v\n%s", err, jsonBuf.String())
	}
	if parsed.ProjectName != "demo" || parsed.TeamSource != "blank" {
		t.Fatalf("unexpected blank JSON snapshot: %+v", parsed)
	}

	out := &syncBuffer{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, RunOptions{
			Collect:  CollectOptions{Paths: paths, Registry: reg, Root: repo, TeamFile: teamFile, GitBranch: func(string) string { return "main" }},
			Out:      out,
			Width:    34,
			Height:   28,
			Interval: 5 * time.Second,
		})
	}()

	time.Sleep(150 * time.Millisecond)
	teamDoc := `---
version: 1
layout:
  mode: sidebar
  max_panes: 3
lead: captain
members:
  captain:
    harness: codex
    role: Captain
workflow:
  - "user -> captain: ship it"
---
`
	if err := os.WriteFile(teamFile, []byte(teamDoc), 0o644); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(out.String(), "@captain") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("live Run returned error: %v", err)
	}
	if !strings.Contains(out.String(), "@captain") {
		t.Fatalf("expected live board refresh to render @captain, got:\n%s", out.String())
	}
}

func TestCollectTeamScopePrecedence(t *testing.T) {
	tmp := t.TempDir()
	paths := config.NewPaths(filepath.Join(tmp, "cfg"), filepath.Join(tmp, "state"))
	if err := paths.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(tmp, "scoped-repo")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	rec, err := paths.RegisterProject(repo)
	if err != nil {
		t.Fatal(err)
	}
	reg, _ := config.LoadHarnessRegistry("", mockLookPath("codex"))

	mc := rex.NewMockClient()
	ses, _ := mc.CreateSession(rec.SessionLabel, repo)
	win, _, _ := mc.CreateWindow(ses.ID, "tab1", repo, nil, nil)

	sessionTeamFile := paths.TaskTeamFilePath(rec.Key, "tab1")
	projectTeamFile := paths.ProjectTeamFilePath(rec.Key)

	store, err := state.Open(paths.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	store.Tasks["tab1"] = &state.Task{
		ID: "tab1", Project: rec.Key, Root: repo, TeamFile: sessionTeamFile,
		SessionID: ses.ID, WindowID: win.ID, Status: state.TaskStatusActive,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := store.Save(); err != nil {
		store.Close()
		t.Fatal(err)
	}
	store.Close()

	baseOpts := CollectOptions{
		Paths:     paths,
		Registry:  reg,
		Client:    mc,
		Root:      repo,
		SessionID: ses.ID,
		WindowID:  win.ID,
		Now:       func() time.Time { return now },
		GitBranch: func(string) string { return "main" },
	}

	// 1. Neither exists -> blank.
	snapBlank := Collect(baseOpts)
	if snapBlank.TeamSource != "blank" || snapBlank.TeamScope != "" {
		t.Fatalf("expected blank snapshot, got %+v", snapBlank)
	}

	// 2. Project-level exists -> board loads project-level team.
	projectDoc := `---
version: 1
layout:
  mode: sidebar
  max_panes: 3
lead: proj_lead
members:
  proj_lead:
    harness: codex
    role: Project Lead
workflow:
  - "user -> proj_lead: project flow"
---
`
	if err := os.WriteFile(projectTeamFile, []byte(projectDoc), 0o644); err != nil {
		t.Fatal(err)
	}
	snapProj := Collect(baseOpts)
	if snapProj.TeamSource != "team.md" || snapProj.TeamScope != "project" || snapProj.TeamFile != projectTeamFile || len(snapProj.Members) != 1 || snapProj.Members[0].Alias != "@proj_lead" {
		t.Fatalf("expected project team snapshot, got %+v", snapProj)
	}
	if rendered := Render(snapProj, RenderOptions{Width: 34, Height: 24, Color: false}); !strings.Contains(rendered, "team.md (project)") {
		t.Fatalf("expected footer to show team.md (project), got:\n%s", rendered)
	}

	// 3. Session-level created -> board switches to session-level team.
	sessionDoc := `---
version: 1
layout:
  mode: sidebar
  max_panes: 3
lead: sess_lead
members:
  sess_lead:
    harness: codex
    role: Session Lead
workflow:
  - "user -> sess_lead: session flow"
---
`
	if err := os.WriteFile(sessionTeamFile, []byte(sessionDoc), 0o644); err != nil {
		t.Fatal(err)
	}
	snapSess := Collect(baseOpts)
	if snapSess.TeamSource != "team.md" || snapSess.TeamScope != "session" || snapSess.TeamFile != sessionTeamFile || len(snapSess.Members) != 1 || snapSess.Members[0].Alias != "@sess_lead" {
		t.Fatalf("expected session team snapshot to override project, got %+v", snapSess)
	}
	if rendered := Render(snapSess, RenderOptions{Width: 34, Height: 24, Color: false}); !strings.Contains(rendered, "team.md (session)") {
		t.Fatalf("expected footer to show team.md (session), got:\n%s", rendered)
	}

	// 4. Explicit --team-file overrides both session and project.
	explicitFile := filepath.Join(tmp, "explicit.md")
	explicitDoc := `---
version: 1
layout:
  mode: sidebar
  max_panes: 3
lead: exp_lead
members:
  exp_lead:
    harness: codex
    role: Explicit Lead
---
`
	if err := os.WriteFile(explicitFile, []byte(explicitDoc), 0o644); err != nil {
		t.Fatal(err)
	}
	expOpts := baseOpts
	expOpts.TeamFile = explicitFile
	snapExp := Collect(expOpts)
	if snapExp.TeamSource != "team.md" || snapExp.TeamScope != "explicit" || snapExp.TeamFile != explicitFile || len(snapExp.Members) != 1 || snapExp.Members[0].Alias != "@exp_lead" {
		t.Fatalf("expected explicit team snapshot to win, got %+v", snapExp)
	}
}
