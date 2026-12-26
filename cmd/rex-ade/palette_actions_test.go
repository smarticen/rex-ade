package main

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/terminal"
)

func TestNativeWorkspaceProjectsTasksAndExactTargets(t *testing.T) {
	s, c, lead, dev := paletteFixture(t)
	fetch := func(mode string, flags ...string) palette {
		t.Helper()
		var b bytes.Buffer
		if err := runPalette(s, append([]string{"--block", lead.ID, "--view", mode}, flags...), &b); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(b.String(), "secret-") {
			t.Fatalf("prompt contained private data")
		}
		var v palette
		if err := json.Unmarshal(b.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	check := func(v palette, want ...string) {
		t.Helper()
		var got []string
		for _, i := range v.Items {
			got = append(got, i.ID)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	projects, _ := s.Paths.ListProjects()
	key := projects[0].Key
	p := "project:" + key
	v := fetch("workspace")
	check(v, p, "task:demo", "task:demo-2", "manage")
	if v.Title != "Projects & Tasks" || v.Items[0].Detail != "2 tasks" || v.Items[1].Detail != "Current" || v.Items[1].Subtitle != "" || v.Items[2].Subtitle != "" || !strings.HasPrefix(v.Items[2].Title, "  ") {
		t.Fatal(v)
	}
	check(fetch("workspace", "--menu", p), p, "new:"+key, "reveal:"+p)
	check(fetch("workspace", "--menu", "task:demo"), "pane:"+lead.ID, "pane:"+dev.ID, "edit:demo", "reveal:task:demo")
	check(fetch("workspace", "--menu", "task:demo-2"), "resume:demo-2", "fresh:demo-2", "edit:demo-2", "reveal:task:demo-2")
	check(fetch("resume"), "resume:demo-2", "manage")
	check(fetch("status"), "pane:"+lead.ID, "pane:"+dev.ID, "status")

	for _, tc := range [][]string{
		{"--view", "bogus"}, {"--menu", p}, {"--view", "resume", "--select", p}, {"--view", "status", "--select", "resume:demo-2"},
		{"--view", "workspace", "--menu", "task:demo", "--select", "fresh:demo"},
		{"--view", "workspace", "--menu", "task:demo", "--select", "edit:demo-2", "--name", "bad"},
		{"--view", "workspace", "--menu", "task:demo-2", "--select", "edit:dem", "--name", "bad"},
		{"--view", "workspace", "--menu", "task:demo-2", "--select", "new:" + key, "--name", "bad"},
		{"--view", "workspace", "--menu", p, "--select", "new:missing", "--name", "bad"},
		{"--select", "fresh:demo-2"},
	} {
		if err := runPalette(s, append([]string{"--block", lead.ID}, tc...), &bytes.Buffer{}); err == nil {
			t.Fatalf("accepted %v", tc)
		}
	}
	if len(c.Sent) != 0 || len(c.Windows) != 1 || c.FocusedBlock != "" {
		t.Fatal("browsing changed Rex")
	}
	if err := runPalette(s, []string{"--block", lead.ID, "--view", "workspace", "--menu", "task:demo-2", "--select", "edit:demo-2", "--name", "历史任务"}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if v = fetch("resume"); v.Items[0].Title != "历史任务" {
		t.Fatal(v)
	}
	for _, id := range []string{p, "task:demo-2"} {
		if err := runPalette(s, []string{"--block", lead.ID, "--view", "workspace", "--menu", id, "--select", "reveal:" + id}, &bytes.Buffer{}); err != nil {
			t.Fatal(err)
		}
	}
	if len(c.LayerRequests) != 1 || len(c.Sent) != 0 {
		t.Fatal("reveal did not reuse the same layer")
	}
	if !strings.Contains(strings.Join(c.LayerRequests[0].Command, " "), "--reveal "+p) {
		t.Fatal(c.LayerRequests)
	}
	layers, _ := c.ListFloatingLayers(lead.SessionID, lead.WindowID)
	nav, ok := consumeNavigation(navigationPath(s.Paths.StateDir, layers[0].Blocks[0].ID))
	if !ok || nav.Reveal != "task:demo-2" {
		t.Fatal(nav)
	}
	if err := s.Paths.RemoveProject(key); err != nil {
		t.Fatal(err)
	}
	if err := runPalette(s, []string{"--block", lead.ID, "--view", "workspace", "--menu", p, "--select", "new:" + key, "--name", "bad"}, &bytes.Buffer{}); err == nil || len(c.Windows) != 1 {
		t.Fatal("created a task from a stale project")
	}
}

func TestNativeMenuByteBudgetIncludesEscapedDataAndFallback(t *testing.T) {
	var tasks []*state.Task
	for i := 0; i < 500; i++ {
		id := strings.Repeat("x", i+1)
		tasks = append(tasks, &state.Task{ID: id, Name: strings.Repeat("中<\"", 180), Status: "closed", Panes: []state.TaskPane{{Lead: true}}})
	}
	v := projectPalette("workspace", origin{}, tasks, nil)
	encoded, _ := json.Marshal(v)
	if len(encoded) >= 512<<10 || len(v.Items) >= len(tasks) || len(v.Items) < 2 || v.Items[len(v.Items)-1].ID != "manage" {
		t.Fatalf("invalid prompt budget %d items %d bytes", len(v.Items), len(encoded))
	}
	v = palette{Title: strings.Repeat("x", 530000)}.bounded()
	if len(v.Items) != 1 || v.Items[0].ID != "manage" {
		t.Fatal("oversized title")
	}
}

func TestNativeStatusDoesNotExposeMessageOrResult(t *testing.T) {
	s, _, lead, dev := paletteFixture(t)
	if err := state.Update(s.Paths.StateDir, func(r *state.Registry) error {
		a := r.Agents[dev.ID]
		a.Phase, a.Result = "blocked", "secret-result"
		r.Messages = append(r.Messages, state.Message{ID: "q", ToBlock: dev.ID, TaskID: "demo", Status: "queued", Body: "private-message"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := runPalette(s, []string{"--block", lead.ID, "--view", "status"}, &b); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "Blocked · Pending") || strings.Contains(b.String(), "private") || strings.Contains(b.String(), "secret-") {
		t.Fatal("status was inaccurate or included private data")
	}
}

func TestNativeCurrentFolderIsBoundToTheSourcePane(t *testing.T) {
	s, c, lead, _ := paletteFixture(t)
	root := t.TempDir()
	_, source, err := c.CreateWindow(lead.SessionID, "shell", root, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	c.BlockCwds[source.ID] = root
	run := func(extra ...string) (palette, error) {
		var buf bytes.Buffer
		args := append([]string{"--block", source.ID, "--view", "workspace"}, extra...)
		if err := runPalette(s, args, &buf); err != nil {
			return palette{}, err
		}
		var v palette
		if buf.Len() > 0 {
			if err := json.Unmarshal(buf.Bytes(), &v); err != nil {
				t.Fatal(err)
			}
		}
		return v, nil
	}
	view, err := run()
	if err != nil || len(view.Items) == 0 || !strings.HasPrefix(view.Items[0].ID, "here:") || view.Items[0].Detail != "Current folder" {
		t.Fatal(view, err)
	}
	here := view.Items[0].ID
	menu, err := run("--menu", here)
	if err != nil || len(menu.Items) != 2 || menu.Items[0].ID != here || !strings.HasPrefix(menu.Items[1].ID, "new:") {
		t.Fatal(menu, err)
	}
	newID := menu.Items[1].ID
	if _, err = run("--menu", here, "--select", newID, "--name", " "); err == nil {
		t.Fatal("accepted a blank name")
	}
	c.BlockCwds[source.ID] = t.TempDir()
	if _, err = run("--menu", here, "--select", newID, "--name", "elsewhere"); err == nil {
		t.Fatal("redirected a task after the terminal changed directory")
	}
	if _, err = run("--menu", here, "--select", here); err == nil {
		t.Fatal("opened the wrong directory")
	}
	if p, err := s.Paths.ListProjects(); err != nil || len(p) != 1 || len(c.Windows) != 2 {
		t.Fatal("browsing modified project state", p, err)
	}
	c.BlockCwds[source.ID] = root
	if _, err = run("--menu", here, "--select", here); err != nil {
		t.Fatal(err)
	}
	if p, err := s.Paths.ListProjects(); err != nil || len(p) != 2 {
		t.Fatal("explicit Open did not register project", p, err)
	}
	if _, err = run("--menu", here); err == nil {
		t.Fatal("accepted stale directory choice after registration")
	}
	view, err = run()
	if err != nil || len(view.Items) == 0 || view.Items[0].ID != "project:"+strings.TrimPrefix(here, "here:") {
		t.Fatal("saved project did not replace temporary folder row", view, err)
	}
}

func TestWorkspaceMenuLeavesRoomForSearchAndPreservesEditValue(t *testing.T) {
	s, _, _, _ := paletteFixture(t)
	const name = "长标题 🔎 项目中需要保留的完整任务名称"
	if err := state.Update(s.Paths.StateDir, func(r *state.Registry) error {
		r.Tasks["demo-2"].Name = name
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	v, err := workspaceActions(s, origin{}, "task:demo-2")
	if err != nil {
		t.Fatal(err)
	}
	projects, err := s.Paths.ListProjects()
	if err != nil {
		t.Fatal(err)
	}
	projectName := projectChoice(projects[0], "").Title
	if terminal.Width(v.Title) > 22 || v.Current != name || v.Automatic || !strings.HasPrefix(v.Items[0].Subtitle, projectName+" · ") || !strings.Contains(v.Items[0].Subtitle, name) {
		t.Fatalf("menu lost the selected task's identity: %+v", v)
	}
}
