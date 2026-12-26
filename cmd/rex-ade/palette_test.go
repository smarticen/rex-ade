package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/layout"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/terminal"
	"github.com/smarticen/rex-ade/internal/tui"
)

func paletteFixture(t *testing.T) (*layout.Scheduler, *rex.MockClient, rex.Block, rex.Block) {
	t.Helper()
	root := t.TempDir()
	paths := config.NewPaths(filepath.Join(root, "cfg"), filepath.Join(root, "state"))
	project, err := paths.RegisterProject(root)
	if err != nil {
		t.Fatal(err)
	}
	client := rex.NewMockClient()
	ses, _ := client.CreateSession("demo", root)
	win, lead, _ := client.CreateWindow(ses.ID, "app", root, nil, nil)
	dev, _ := client.SplitBlock(rex.SplitRequest{SessionID: ses.ID, WindowID: win.ID, AnchorBlock: lead.ID, Label: "@dev"})
	client.BlockCwds[lead.ID] = filepath.Join(root, "other")
	if err := state.Update(paths.StateDir, func(reg *state.Registry) error {
		reg.Sessions[root] = ses.ID
		task := &state.Task{ID: "demo", Name: "工作区", Status: "active", Root: root, Project: project.Key, SessionID: ses.ID, WindowID: win.ID}
		for _, block := range []rex.Block{lead, dev} {
			reg.Agents[block.ID] = &state.Agent{Block: block.ID, Alias: block.Label, Session: ses.ID, Window: win.ID, TaskID: task.ID, Harness: "codex", Root: root, Lead: block.ID == lead.ID}
			task.Panes = append(task.Panes, state.TaskPane{BlockID: block.ID, Alias: block.Label, Lead: block.ID == lead.ID, Harness: "codex", PaneToken: "secret-token", AgentSessionID: "secret-session"})
		}
		reg.Tasks[task.ID] = task
		reg.Tasks["demo-2"] = &state.Task{ID: "demo-2", Name: "History", Status: "closed", Root: root, Panes: []state.TaskPane{{Lead: true, Alias: "@lead"}}}
		reg.Tasks["archive"] = &state.Task{ID: "archive", Status: "archived", Root: root}
		reg.Messages = []state.Message{{ID: "m", Body: "secret-body"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return &layout.Scheduler{Client: client, Paths: paths}, client, lead, dev
}

func TestPaletteOffersOnlyRelevantDataAndValidatesSelection(t *testing.T) {
	s, c, lead, dev := paletteFixture(t)
	run := func(extra ...string) (string, error) {
		var b bytes.Buffer
		flags := []string{"--session", lead.SessionID, "--block", lead.ID}
		err := runPalette(s, append(flags, extra...), &b)
		return b.String(), err
	}
	raw, err := run()
	if err != nil {
		t.Fatal(err)
	}
	var view palette
	if err := json.Unmarshal([]byte(raw), &view); err != nil {
		t.Fatal(err)
	}
	if view.Current != "工作区" || len(view.Items) != 6 || view.Items[0].Title != "@lead" {
		t.Fatal(raw)
	}
	for _, bad := range []string{"secret-", "archive", "--command"} {
		if strings.Contains(raw, bad) {
			t.Fatal("unrelated data in picker", raw)
		}
	}
	for _, want := range []string{"pane:" + dev.ID, "project:", "rename:demo", "resume:demo-2", "manage"} {
		if !strings.Contains(raw, want) {
			t.Fatal("missing", want, raw)
		}
	}
	if _, err := run("--select", "pane:"+dev.ID); err != nil || c.FocusedBlock != dev.ID {
		t.Fatal(c.FocusedBlock, err)
	}
	if _, err := run("--select", "rename:demo", "--name", `- 中文 'name' $HOME`); err != nil {
		t.Fatal(err)
	}
	snap, _ := state.Snapshot(s.Paths.StateDir)
	if snap.Tasks["demo"].Name != `- 中文 'name' $HOME` {
		t.Fatal(snap.Tasks["demo"].Name)
	}
	_ = c.SetBlockLabel(dev.ID, "different")
	c.FocusedBlock = ""
	for _, id := range []string{"pane:" + dev.ID, "pane:unknown", "rename:demo-2", "rename:demo", "focus:demo-2", "project:missing", "focus:dem", "unknown"} {
		if _, err := run("--select", id); err == nil {
			t.Error("accepted", id)
		}
	}
	if len(c.Sent) != 0 || c.FocusedBlock != "" || len(c.Windows) != 1 {
		t.Fatal("stale picker acted on a pane", c)
	}
}

func TestOriginResolvesInvokingPaneInsteadOfFloatingCwd(t *testing.T) {
	s, c, lead, _ := paletteFixture(t)
	t.Setenv("REX_ADE_ROOT", t.TempDir())
	t.Setenv("REX_BLOCK", "unrelated")
	o, err := resolveOrigin(c, s.Paths, lead.ID, lead.SessionID, "", "")
	if err != nil || o.Task == nil || o.Task.ID != "demo" || o.Root == os.Getenv("REX_ADE_ROOT") || o.WindowID != lead.WindowID {
		t.Fatal(o, err)
	}
	if _, err := resolveOrigin(c, s.Paths, lead.ID, "other", "", ""); err == nil {
		t.Fatal("mixed sessions")
	}
	if _, err := resolveOrigin(c, s.Paths, lead.ID, "", "other", ""); err == nil {
		t.Fatal("mixed windows")
	}
	if _, err := resolveOrigin(c, s.Paths, "unmanaged", "", "", ""); err == nil {
		t.Fatal("unidentified pane")
	}
}

func TestManagerReusesLayerAndConsumesOnlyItsOwnRequest(t *testing.T) {
	s, c, lead, _ := paletteFixture(t)
	opts := manageOptions{StateDir: s.Paths.StateDir, Root: t.TempDir(), BlockID: lead.ID, SessionID: lead.SessionID, WindowID: lead.WindowID, Quiet: true}
	if err := openManagerLayer(c, opts); err != nil {
		t.Fatal(err)
	}
	layers, err := c.ListFloatingLayers(lead.SessionID, lead.WindowID)
	if err != nil || len(layers) != 1 {
		t.Fatal(layers, err)
	}
	block := layers[0].Blocks[0].ID
	for _, next := range []manageOptions{{Tab: "projects"}, {Tab: "tasks", Scope: "closed"}} {
		opts.Tab, opts.Scope = next.Tab, next.Scope
		if err := openManagerLayer(c, opts); err != nil {
			t.Fatal(err)
		}
	}
	if len(c.LayerRequests) != 1 || len(c.Sent) != 0 {
		t.Fatalf("unnecessary pane or keystrokes %+v", c)
	}
	if _, ok := consumeNavigation(navigationPath(opts.StateDir, "other")); ok {
		t.Fatal("wrong instance")
	}
	path := navigationPath(opts.StateDir, block)
	nav, ok := consumeNavigation(path)
	tab, scope, root := nav.Focus, nav.Scope, nav.Root
	expected, _ := config.ResolveProjectRoot(opts.Root)
	if !ok || tab != tui.FocusTask || scope != tui.ScopeClosed || root != expected {
		t.Fatal(tab, scope, root, ok)
	}
	if _, ok := consumeNavigation(path); ok {
		t.Fatal("request replay")
	}
	if err := os.WriteFile(path, []byte(`{"Tab":"delete"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, ok := consumeNavigation(path); ok {
		t.Fatal("invalid action")
	}
	if path := navigationPath(opts.StateDir, "../../bad"); filepath.Dir(path) != filepath.Join(opts.StateDir, "ui") {
		t.Fatal(path)
	}
}

func TestManagerSelectionDoesNotOpenWrongProjectOrRecreateClosedTab(t *testing.T) {
	s, c, lead, _ := paletteFixture(t)
	projects, _ := s.Paths.ListProjects()
	if err := applyManagerResult(s, tui.ManagerResult{Action: tui.ManagerCreateTask, ProjectKey: projects[0].Key, ProjectRoot: t.TempDir(), TaskName: "wrong project"}); err == nil {
		t.Fatal("started a task under the wrong root")
	}
	if err := applyManagerResult(s, tui.ManagerResult{Action: tui.ManagerOpenProject, ProjectKey: projects[0].Key, ProjectRoot: t.TempDir()}); err == nil {
		t.Fatal("stale project opened")
	}
	if err := applyManagerResult(s, tui.ManagerResult{Action: tui.ManagerResume, TaskID: "demo", TaskStatus: state.TaskStatusActive}); err != nil || c.FocusedWindow != lead.WindowID {
		t.Fatal(err)
	}
	_ = c.CloseWindow(lead.WindowID)
	if err := applyManagerResult(s, tui.ManagerResult{Action: tui.ManagerResume, TaskID: "demo", TaskStatus: state.TaskStatusActive}); err == nil || len(c.Windows) != 0 {
		t.Fatal("focus restored closed tab", err)
	}
}

func TestTaskTableUsesCellsAndStripsControls(t *testing.T) {
	var b bytes.Buffer
	printTaskTable(&b, []*state.Task{
		{Name: "架构与👩‍💻团队协作工具的开发", Root: "/very-长长长长目录名称", Status: "active"},
		{Name: "x\x1b[2Jbad", Root: "/short", Status: "closed"},
	})
	lines := strings.Split(strings.TrimSpace(b.String()), "\n")
	if len(lines) != 3 || !utf8.ValidString(b.String()) || strings.Contains(b.String(), "\x1b") {
		t.Fatal(b.String())
	}
	for i, status := range []string{"STATUS", "active", "closed"} {
		prefix, _, ok := strings.Cut(lines[i], status)
		if !ok || terminal.Width(prefix) != 19 {
			t.Fatal(b.String())
		}
	}
}

func TestStaleEnvironmentDoesNotOverrideLiveTeam(t *testing.T) {
	s, client, lead, _ := paletteFixture(t)
	t.Setenv("REX_BLOCK", lead.ID)
	t.Setenv("REX_ADE_TASK", "previous")
	t.Setenv("REX_ADE_TEAM_FILE", filepath.Join(t.TempDir(), "old.md"))
	t.Setenv("REX_ADE_TASK_TEAM_FILE", os.Getenv("REX_ADE_TEAM_FILE"))
	_, got, err := resolveTeamTarget(client, s.Paths, "", "session")
	if err != nil || got.Path == os.Getenv("REX_ADE_TEAM_FILE") || !strings.HasSuffix(got.Path, "--demo.md") {
		t.Fatalf("used stale session: %+v %v", got, err)
	}
	_, got, err = resolveTeamTarget(client, s.Paths, "", "")
	if err != nil || got.Path == os.Getenv("REX_ADE_TEAM_FILE") {
		t.Fatalf("used stale team: %+v %v", got, err)
	}
}

func TestSwitcherDistinguishesTasksAndOnlyOffersRestorableTabs(t *testing.T) {
	var tasks []*state.Task
	for _, id := range []string{"api", "api-2", "broken", "web"} {
		task := &state.Task{ID: id, Name: "Search", Status: state.TaskStatusClosed, Root: "/project",
			Panes: []state.TaskPane{{Alias: "@lead", Lead: id != "broken"}}}
		if id == "web" {
			task.Name = "Navigation"
		}
		tasks = append(tasks, task)
	}
	view := projectPalette("switch", origin{}, tasks, nil)
	if len(view.Items) != 4 || view.Items[0].Subtitle != "project · api" || view.Items[1].Subtitle != "project · api-2" ||
		view.Items[2].ID != "resume:web" || view.Items[2].Subtitle != "project" {
		t.Fatal(view.Items)
	}
}

func TestSwitcherRejectsChangedResumeTarget(t *testing.T) {
	s, client, lead, _ := paletteFixture(t)
	for _, id := range []string{"archive", "demo"} {
		if err := runPalette(s, []string{"--block", lead.ID, "--select", "resume:" + id}, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "no longer closed") {
			t.Fatalf("stale resume for %s: %v", id, err)
		}
	}
	if len(client.Windows) != 1 || client.FocusedWindow != "" {
		t.Fatal("unexpected side effect")
	}
}
