package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/layout"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/tui"
)

func TestOpenManagerLayerCreatesFloatingLayer(t *testing.T) {
	root := t.TempDir()
	paths := config.NewPaths(filepath.Join(root, "cfg"), filepath.Join(root, "state"))
	client := rex.NewMockClient()
	ses, err := client.CreateSession("proj", root)
	if err != nil {
		t.Fatal(err)
	}
	win, blk, err := client.CreateWindow(ses.ID, "task:auth", root, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("REX_ADE_STATE_DIR", paths.StateDir)
	t.Setenv("REX_ADE_CONFIG_DIR", paths.ConfigDir)
	t.Setenv("REX_ADE_ROOT", root)
	t.Setenv("REX_CLIENT", "client:app")
	t.Setenv("REX_ADE_THEME", "light")
	t.Setenv("NO_COLOR", "1")

	opts := manageOptions{
		SessionID: ses.ID,
		WindowID:  win.ID,
		BlockID:   blk.ID,
		Root:      root,
		Tab:       "projects",
		Scope:     "here",
	}
	if err := openManagerLayer(client, opts); err != nil {
		t.Fatal(err)
	}
	if len(client.LayerRequests) != 1 {
		t.Fatalf("expected 1 layer request, got %d", len(client.LayerRequests))
	}
	req := client.LayerRequests[0]
	if req.SessionID != ses.ID || req.WindowID != win.ID {
		t.Fatalf("layer request bound to wrong window: %+v", req)
	}
	if req.Label != managerPaneLabel || !req.Focus {
		t.Fatalf("layer request label/focus wrong: %+v", req)
	}
	wantBounds := [4]float64{managerBoundsX, managerBoundsY, managerBoundsW, managerBoundsH}
	if req.Bounds != wantBounds {
		t.Fatalf("bounds = %v, want %v", req.Bounds, wantBounds)
	}
	wantRoot, err := config.ResolveProjectRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	if req.Cwd != wantRoot {
		t.Fatalf("cwd = %q, want %q", req.Cwd, wantRoot)
	}
	if req.Env["REX_ADE_THEME"] != "light" || req.Env["NO_COLOR"] != "1" {
		t.Fatal("floating manager ignored terminal style")
	}
	if req.Env["REX_CLIENT"] != "client:app" || req.Env["REX_BLOCK"] != "" {
		t.Fatal("lost invoking app or copied source identity", req.Env)
	}
	if req.Env["REX_ADE_STATE_DIR"] != paths.StateDir || req.Env["REX_ADE_CONFIG_DIR"] != paths.ConfigDir {
		t.Fatalf("env missing ade dirs: %+v", req.Env)
	}
	if len(req.Command) < 2 || req.Command[1] != "manage" {
		t.Fatalf("command = %v, want rex-ade manage ...", req.Command)
	}
	joined := strings.Join(req.Command, " ")
	for _, want := range []string{"--inside", "--root " + wantRoot, "--tab projects", "--scope here"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("command %q missing %q", joined, want)
		}
	}
	if exe, err := os.Executable(); err == nil && req.Command[0] != exe {
		t.Fatalf("command[0] = %q, want current executable %q", req.Command[0], exe)
	}
}

func TestOpenManagerLayerReusesExistingPane(t *testing.T) {
	root := t.TempDir()
	client := rex.NewMockClient()
	ses, err := client.CreateSession("proj", root)
	if err != nil {
		t.Fatal(err)
	}
	win, blk, err := client.CreateWindow(ses.ID, "task:auth", root, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	opts := manageOptions{SessionID: ses.ID, WindowID: win.ID, BlockID: blk.ID, Root: root}
	if err := openManagerLayer(client, opts); err != nil {
		t.Fatal(err)
	}
	if len(client.LayerRequests) != 1 {
		t.Fatalf("expected 1 initial layer request, got %d", len(client.LayerRequests))
	}
	layers, err := client.ListFloatingLayers(ses.ID, win.ID)
	if err != nil || len(layers) != 1 {
		t.Fatalf("expected 1 floating layer, got %d (err=%v)", len(layers), err)
	}

	if err := openManagerLayer(client, opts); err != nil {
		t.Fatal(err)
	}
	if len(client.LayerRequests) != 1 {
		t.Fatalf("reuse should not create a second layer, got %d requests", len(client.LayerRequests))
	}
	if client.RaisedLayer != layers[0].LayerID {
		t.Fatalf("RaisedLayer = %q, want %q", client.RaisedLayer, layers[0].LayerID)
	}
	if client.FocusedBlock != layers[0].Blocks[0].ID {
		t.Fatalf("FocusedBlock = %q, want %q", client.FocusedBlock, layers[0].Blocks[0].ID)
	}
}

func TestMaybeOpenManagerSkipsWithoutTerminal(t *testing.T) {
	root := t.TempDir()
	client := rex.NewMockClient()
	ses, _ := client.CreateSession("proj", root)
	_, blk, _ := client.CreateWindow(ses.ID, "task:auth", root, nil, nil)
	sched := &layout.Scheduler{Client: client, Paths: config.NewPaths(filepath.Join(root, "cfg"), filepath.Join(root, "state"))}
	t.Setenv("REX_BLOCK", blk.ID)

	if maybeOpenManager(sched, manageOptions{Tab: "tasks"}) {
		t.Fatal("maybeOpenManager should return false when stdin/stdout is not a terminal")
	}
	if len(client.LayerRequests) != 0 {
		t.Fatalf("unexpected layer created: %+v", client.LayerRequests)
	}
	if _, ok := client.Blocks[blk.ID]; !ok {
		t.Fatalf("block %q missing", blk.ID)
	}
}

func TestManagerInitialSelection(t *testing.T) {
	cases := []struct {
		opts  manageOptions
		tab   tui.TreeFocus
		scope tui.Scope
	}{
		{manageOptions{}, tui.FocusTask, tui.ScopeAll},
		{manageOptions{Tab: "projects"}, tui.FocusProject, tui.ScopeAll},
		{manageOptions{Tab: "PROJECTS", Scope: "closed"}, tui.FocusProject, tui.ScopeClosed},
		{manageOptions{Scope: "here"}, tui.FocusTask, tui.ScopeHere},
		{manageOptions{Scope: "active"}, tui.FocusTask, tui.ScopeActive},
	}
	for _, tc := range cases {
		tab, scope := managerInitialSelection(tc.opts)
		if tab != tc.tab || scope != tc.scope {
			t.Fatalf("managerInitialSelection(%+v) = (%v,%v), want (%v,%v)", tc.opts, tab, scope, tc.tab, tc.scope)
		}
	}
}

type failingLayerClient struct {
	rex.Client
	createErr error
	raiseErr  error
}

func (f failingLayerClient) CreateLayer(req rex.LayerRequest) (rex.Layer, error) {
	if f.createErr != nil {
		return rex.Layer{}, f.createErr
	}
	return f.Client.CreateLayer(req)
}

func (f failingLayerClient) RaiseLayer(sessionID, layerID string) error {
	if f.raiseErr != nil {
		return f.raiseErr
	}
	return f.Client.RaiseLayer(sessionID, layerID)
}

func TestOpenManagerLayerAllowsSessionOnly(t *testing.T) {
	root := t.TempDir()
	client := rex.NewMockClient()
	ses, err := client.CreateSession("proj", root)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := client.CreateWindow(ses.ID, "task:auth", root, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := openManagerLayer(client, manageOptions{SessionID: ses.ID, Root: root}); err != nil {
		t.Fatalf("session-only openManagerLayer failed: %v", err)
	}
	if len(client.LayerRequests) != 1 || client.LayerRequests[0].WindowID != "" {
		t.Fatalf("LayerRequests = %+v", client.LayerRequests)
	}
}

func TestOpenManagerLayerRestoresMinimizedPane(t *testing.T) {
	root := t.TempDir()
	client := rex.NewMockClient()
	ses, err := client.CreateSession("proj", root)
	if err != nil {
		t.Fatal(err)
	}
	win, blk, err := client.CreateWindow(ses.ID, "task:auth", root, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	opts := manageOptions{SessionID: ses.ID, WindowID: win.ID, BlockID: blk.ID, Root: root}
	if err := openManagerLayer(client, opts); err != nil {
		t.Fatal(err)
	}
	layers, err := client.ListFloatingLayers(ses.ID, win.ID)
	if err != nil || len(layers) != 1 {
		t.Fatalf("expected 1 floating layer, got %d (err=%v)", len(layers), err)
	}
	if err := client.SetLayerState(ses.ID, layers[0].LayerID, "minimized", false); err != nil {
		t.Fatal(err)
	}
	client.RaisedLayer = ""
	client.FocusedBlock = ""

	if err := openManagerLayer(client, opts); err != nil {
		t.Fatalf("reuse of minimized layer failed: %v", err)
	}
	if len(client.LayerRequests) != 1 {
		t.Fatalf("restoring should not create a second layer, got %d requests", len(client.LayerRequests))
	}
	last := client.LayerStates[len(client.LayerStates)-1]
	if last != (rex.LayerStateCall{SessionID: ses.ID, LayerID: layers[0].LayerID, State: "normal", Focus: true}) {
		t.Fatalf("layer state call = %+v", last)
	}
	if client.RaisedLayer != layers[0].LayerID || client.FocusedBlock != layers[0].Blocks[0].ID {
		t.Fatalf("restored layer not focused: raised=%q focused=%q", client.RaisedLayer, client.FocusedBlock)
	}
}

func TestOpenManagerLayerReturnsReuseErrors(t *testing.T) {
	root := t.TempDir()
	client := rex.NewMockClient()
	ses, err := client.CreateSession("proj", root)
	if err != nil {
		t.Fatal(err)
	}
	win, blk, err := client.CreateWindow(ses.ID, "task:auth", root, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	opts := manageOptions{SessionID: ses.ID, WindowID: win.ID, BlockID: blk.ID, Root: root}
	if err := openManagerLayer(client, opts); err != nil {
		t.Fatal(err)
	}
	wrapped := failingLayerClient{Client: client, raiseErr: errors.New("raise failed")}
	if err := openManagerLayer(wrapped, opts); err == nil {
		t.Fatal("expected RaiseLayer error to propagate during reuse")
	}
}

func TestOpenManagerFromContextFallsBackOnLayerError(t *testing.T) {
	root := t.TempDir()
	mock := rex.NewMockClient()
	ses, err := mock.CreateSession("proj", root)
	if err != nil {
		t.Fatal(err)
	}
	_, blk, err := mock.CreateWindow(ses.ID, "task:auth", root, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	failing := failingLayerClient{Client: mock, createErr: errors.New("session.new_layer unsupported")}
	sched := &layout.Scheduler{Client: failing, Paths: config.NewPaths(filepath.Join(root, "cfg"), filepath.Join(root, "state"))}
	if openManagerFromContext(sched, manageOptions{BlockID: blk.ID, Tab: "tasks"}) {
		t.Fatal("expected false so callers fall back when layer creation fails")
	}
	if len(mock.LayerRequests) != 0 {
		t.Fatalf("failed layer should not create a request: %+v", mock.LayerRequests)
	}
}

func TestManagerScopeForTaskList(t *testing.T) {
	cases := []struct {
		status string
		here   bool
		all    bool
		scope  string
		ok     bool
	}{
		{"", false, false, "all", true},
		{"", true, false, "here", true},
		{"", true, true, "all", true},
		{"", false, true, "all", true},
		{"active", false, false, "active", true},
		{" Closed ", false, true, "closed", true},
		{"closed", true, true, "closed", true},
		{"active", true, false, "", false},
		{"closed", true, false, "", false},
		{"archived", false, false, "", false},
		{"bogus", false, true, "", false},
	}
	for _, tc := range cases {
		scope, ok := managerScopeForTaskList(tc.status, tc.here, tc.all)
		if scope != tc.scope || ok != tc.ok {
			t.Fatalf("managerScopeForTaskList(%q, %v, %v) = (%q, %v), want (%q, %v)", tc.status, tc.here, tc.all, scope, ok, tc.scope, tc.ok)
		}
	}
}

func TestReusedManagerAcceptsExplicitRootWithoutResettingView(t *testing.T) {
	s, c, lead, _ := paletteFixture(t)
	opts := manageOptions{StateDir: s.Paths.StateDir, SessionID: lead.SessionID, WindowID: lead.WindowID, Root: t.TempDir(), Quiet: true, RootSet: true}
	if err := openManagerLayer(c, opts); err != nil {
		t.Fatal(err)
	}
	opts.Root = t.TempDir()
	if err := openManagerLayer(c, opts); err != nil {
		t.Fatal(err)
	}
	layers, err := c.ListFloatingLayers(lead.SessionID, lead.WindowID)
	if err != nil || len(layers) != 1 {
		t.Fatal(layers, err)
	}
	request, ok := consumeNavigation(navigationPath(opts.StateDir, layers[0].Blocks[0].ID))
	got, dir := request.Focus, request.Root
	want, _ := config.ResolveProjectRoot(opts.Root)
	if !ok || got != tui.KeepFocus || dir != want {
		t.Fatal(got, dir, ok)
	}
}
