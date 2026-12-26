package layout

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/session"
	"github.com/smarticen/rex-ade/internal/state"
)

type failingRex struct {
	*splitRecorder
	onSplit func(int, rex.SplitRequest) (rex.Block, error)
	splits  int
	listErr error
	lists   int
}

func (c *failingRex) SplitBlock(req rex.SplitRequest) (rex.Block, error) {
	c.splits++
	return c.onSplit(c.splits, req)
}

func (c *failingRex) ListBlocks(session, window string) ([]rex.Block, error) {
	c.lists++
	if c.listErr != nil {
		return nil, c.listErr
	}
	return c.splitRecorder.ListBlocks(session, window)
}

func contextFiles(t *testing.T, paths config.Paths) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(paths.ContextDir)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(paths.ContextDir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		out[entry.Name()] = string(data)
	}
	return out
}

func TestLaunchRollbackIsLimitedToThisAttempt(t *testing.T) {
	for _, failure := range []string{"lead", "board", "worker", "last", "existing-id", "duplicate-id", "exited", "moved"} {
		t.Run(failure, func(t *testing.T) {
			root, paths, client, s, _, file := setupMixedTeam(t)
			ses, _ := client.CreateSession("dev", root)
			win, launcher, _ := client.CreateWindow(ses.ID, "shell", root, nil, nil)
			_ = client.SetBlockLabel(launcher.ID, "shell")
			user, _ := client.SplitBlock(rex.SplitRequest{SessionID: ses.ID, WindowID: win.ID, Label: "editor", AnchorBlock: launcher.ID, Direction: "right"})
			save := contextFiles(t, paths)
			broken := &failingRex{splitRecorder: client}
			var lead rex.Block
			broken.onSplit = func(n int, r rex.SplitRequest) (rex.Block, error) {
				if failure == []string{"lead", "board", "worker", "last"}[n-1] {
					return rex.Block{}, errors.New("split failed")
				}
				if failure == "existing-id" && n == 2 {
					return client.GetBlock(user.ID)
				}
				if failure == "duplicate-id" && n == 3 {
					return lead, nil
				}
				b, err := client.SplitBlock(r)
				if n == 1 {
					lead = b
				}
				if n == 4 {
					switch failure {
					case "exited":
						_ = client.CloseBlock(lead.ID)
					case "moved":
						moved := lead
						moved.WindowID = "different-window"
						client.Blocks[moved.ID] = moved
					}
				}
				return b, err
			}
			s.Client = broken
			if _, err := s.StartWithOptions(launcher.ID, root, []string{"@coder", "@reviewer"}, StartOptions{TeamFile: file, TaskName: "tx"}); err == nil {
				t.Fatal("failed start reported success")
			}
			want := 2
			if failure == "moved" {
				want++
			}
			if len(client.Blocks) != want || client.Blocks[launcher.ID].Label != "shell" || client.Blocks[user.ID].Label != "editor" {
				t.Fatalf("unexpected remaining panes %+v", client.Blocks)
			}
			if !reflect.DeepEqual(save, contextFiles(t, paths)) {
				t.Fatal("temporary context leaked")
			}
			reg, err := state.Snapshot(paths.StateDir)
			if err != nil || len(reg.Agents) != 0 || len(reg.Tasks) != 0 {
				t.Fatal(reg, err)
			}
		})
	}
}

func TestResumeRollbackKeepsOriginalSnapshotAndContexts(t *testing.T) {
	root, paths, client, s, _, file := setupMixedTeam(t)
	ses, _ := client.CreateSession("dev", root)
	win, launcher, _ := client.CreateWindow(ses.ID, "shell", root, nil, nil)
	_, err := s.StartWithOptions(launcher.ID, root, []string{"@coder", "@reviewer"}, StartOptions{TeamFile: file, TaskName: "tx"})
	if err != nil {
		t.Fatal(err)
	}
	_ = client.CloseWindow(win.ID)
	before, _, err := s.RefreshTasks()
	if err != nil || len(before) != 1 || before[0].Status != "closed" {
		t.Fatal(err, before)
	}
	contexts := contextFiles(t, paths)
	c := &failingRex{splitRecorder: client, onSplit: func(n int, r rex.SplitRequest) (rex.Block, error) {
		if n == 3 {
			return rex.Block{}, errors.New("last worker failed")
		}
		return client.SplitBlock(r)
	}}
	s.Client = c
	_, err = s.ResumeTask(ResumeOptions{TaskQuery: "tx", Fresh: true, NewTab: true})
	if err == nil || !strings.Contains(err.Error(), "last worker failed") {
		t.Fatal(err)
	}
	if len(client.Blocks)+len(client.Windows) != 0 {
		t.Fatalf("orphaned window %#v", client.Windows)
	}
	after, _, err := s.RefreshTasks()
	if err != nil || !reflect.DeepEqual(before, after) || !reflect.DeepEqual(contexts, contextFiles(t, paths)) {
		t.Fatal("failed restore changed existing task", err)
	}
}

func TestMovedLauncherIsRetainedAfterCommit(t *testing.T) {
	root, paths, client, s, _, file := setupMixedTeam(t)
	ses, _ := client.CreateSession("dev", root)
	_, launcher, _ := client.CreateWindow(ses.ID, "shell", root, nil, nil)
	c := &failingRex{splitRecorder: client, onSplit: func(n int, r rex.SplitRequest) (rex.Block, error) {
		b, err := client.SplitBlock(r)
		moved := launcher
		moved.WindowID = "user-tab"
		client.Blocks[moved.ID] = moved
		return b, err
	}}
	s.Client = c
	var warnings []error
	s.Warn = func(err error) { warnings = append(warnings, err) }
	blocks, err := s.StartWithOptions(launcher.ID, root, nil, StartOptions{TeamFile: file, TaskName: "tx", NoBoard: true})
	if err != nil || len(blocks) != 1 || len(warnings) != 1 || client.Blocks[launcher.ID].WindowID != "user-tab" {
		t.Fatal(blocks, err, warnings)
	}
	r, err := state.Snapshot(paths.StateDir)
	if err != nil || r.Tasks["tx"] == nil {
		t.Fatal(r, err)
	}
}

func TestRefreshCoalescesSessionsAndSkipsProbeErrors(t *testing.T) {
	root, paths, client, s, _, file := setupMixedTeam(t)
	ses, _ := client.CreateSession("dev", root)
	for i := 1; i <= 3; i++ {
		_, anchor, _ := client.CreateWindow(ses.ID, "tab", root, nil, nil)
		if _, err := s.StartWithOptions(anchor.ID, root, nil, StartOptions{TaskName: fmt.Sprintf("task-%d", i), TeamFile: file}); err != nil {
			t.Fatal(err)
		}
	}
	c := &failingRex{splitRecorder: client, listErr: errors.New("offline")}
	s.Client = c
	tasks, online, err := s.RefreshTasks()
	if online || err != nil || c.lists != 1 || len(tasks) != 3 {
		t.Fatal(online, err, c.lists, tasks)
	}
	reg, _ := state.Snapshot(paths.StateDir)
	for _, task := range reg.Tasks {
		if task.Status != "active" {
			t.Fatal("offline probe closed task", task)
		}
	}
	if _, err := s.ResumeTask(ResumeOptions{TaskQuery: "task-1", ExpectedStatus: state.TaskStatusActive}); err == nil {
		t.Fatal("focused unverified task")
	}
}

func TestWorkerLayoutUsesSlotOrderAndEqualHeights(t *testing.T) {
	c := rex.NewMockClient()
	reg := &state.Registry{Agents: map[string]*state.Agent{}, Tasks: map[string]*state.Task{}}
	task := &state.Task{ID: "t", Manual: true, Root: "/repo", SessionID: "s", WindowID: "w"}
	reg.Tasks["t"] = task
	var blocks []rex.Block
	for i := range 5 {
		id := fmt.Sprint(i)
		p := state.TaskPane{Order: i, Alias: "@role" + id, BlockID: id, Lead: i == 0}
		task.Panes = append(task.Panes, p)
		reg.Agents[id] = agentFor(task, p, time.Unix(int64(10-i), 0))
		b := rex.Block{ID: id, SessionID: "s", WindowID: "w", Label: p.Alias}
		blocks = append(blocks, b)
		c.Blocks[id] = b
	}
	_, workers, err := tabMembers(reg, config.ProjectRecord{Root: "/repo"}, SpawnOptions{SessionID: "s", WindowID: "w"}, blocks)
	if err != nil {
		t.Fatal(err)
	}
	s := Scheduler{Client: c}
	s.balanceWorkers("s", workers)
	if len(c.Resizes) != 3 {
		t.Fatal(c.Resizes)
	}
	for i, r := range c.Resizes {
		if r.Direction != "vertical" || r.BeforeBlockID != fmt.Sprint(i+1) || math.Abs(r.Ratio-1/float64(4-i)) > 1e-8 {
			t.Fatal(r)
		}
	}
}

func TestStartInSurvivingShellReleasesPreviousTask(t *testing.T) {
	root, paths, client, s, _, file := setupMixedTeam(t)
	ses, _ := client.CreateSession("dev", root)
	win, launcher, _ := client.CreateWindow(ses.ID, "shell", root, nil, nil)
	opts := StartOptions{KeepShell: true, NoBoard: true, TaskName: "old", TeamFile: file}
	first, err := s.StartWithOptions(launcher.ID, root, nil, opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.CloseBlock(first[0].ID); err != nil {
		t.Fatal(err)
	}
	opts.TaskName = "new"
	next, err := s.StartWithOptions(launcher.ID, root, nil, opts)
	if err != nil {
		t.Fatal(err)
	}
	r, err := state.Snapshot(paths.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	if old := r.Tasks["old"]; old.Status != state.TaskStatusClosed || !r.Agents[first[0].ID].Released || old.Panes[0].Closed {
		t.Fatalf("old task: %+v", old)
	}
	if current := r.FindTaskByWindow(ses.ID, win.ID); current == nil || current.ID != "new" || current.Panes[0].BlockID != next[0].ID {
		t.Fatalf("new owner: %+v", current)
	}
}

type existingWindowRex struct {
	*splitRecorder
	win  rex.Window
	pane rex.Block
}

func (c *existingWindowRex) CreateWindow(string, string, string, []string, map[string]string) (rex.Window, rex.Block, error) {
	return c.win, c.pane, nil
}

func TestExistingWindowReplyNeverChangesUserTab(t *testing.T) {
	root, paths, client, s, _, _ := setupMixedTeam(t)
	project, err := s.EnsureProject(root)
	if err != nil {
		t.Fatal(err)
	}
	win, pane, _ := client.CreateWindow(project.Session.ID, "user", root, nil, nil)
	_ = client.SetBlockLabel(pane.ID, "editor")
	pane = client.Blocks[pane.ID]
	before := contextFiles(t, paths)
	s.Client = &existingWindowRex{client, win, pane}
	if _, err = s.CreateTask(project.Project, project.Session.ID, "attempt", false); err == nil {
		t.Fatal("accepted returned user pane")
	}
	if len(client.Blocks) != 1 || client.Blocks[pane.ID].Label != "editor" || !reflect.DeepEqual(contextFiles(t, paths), before) {
		t.Fatalf("modified existing user tab or leaked context: %+v", client.Blocks)
	}
}

func TestSpawnFailsIfLeadDisappearsBeforeCommit(t *testing.T) {
	root, paths, client, s, _, file := setupMixedTeam(t)
	ses, _ := client.CreateSession("dev", root)
	win, launcher, _ := client.CreateWindow(ses.ID, "shell", root, nil, nil)
	items, err := s.StartWithOptions(launcher.ID, root, nil, StartOptions{TeamFile: file, NoBoard: true, TaskName: "tx"})
	if err != nil {
		t.Fatal(err)
	}
	rec, err := paths.RegisterProject(root)
	if err != nil {
		t.Fatal(err)
	}
	s.Client = &failingRex{splitRecorder: client, onSplit: func(_ int, r rex.SplitRequest) (rex.Block, error) {
		b, err := client.SplitBlock(r)
		_ = client.CloseBlock(items[0].ID)
		return b, err
	}}
	if _, err = s.SpawnMember(rec, SpawnOptions{SessionID: ses.ID, WindowID: win.ID, Member: "coder"}); err == nil {
		t.Fatal("spawned without a lead")
	}
	reg, err := state.Snapshot(paths.StateDir)
	if err != nil || len(reg.Tasks["tx"].Panes) != 1 || len(client.Blocks) != 0 {
		t.Fatalf("orphaned worker: %+v, %v", client.Blocks, err)
	}
}

func TestProjectCloseUsesLastLivePanesAndRejectsUnownedBlocks(t *testing.T) {
	root, paths, client, s, _, file := setupMixedTeam(t)
	project, err := s.EnsureProject(root)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(paths.ProjectTeamFilePath(project.Project.Key), doc, 0600); err != nil {
		t.Fatal(err)
	}
	sid := project.Session.ID
	created, err := s.CreateTask(project.Project, sid, "team", false)
	if err != nil {
		t.Fatal(err)
	}
	worker, err := s.SpawnMember(project.Project, SpawnOptions{SessionID: sid, WindowID: created.Window.ID, Member: "coder"})
	if err != nil {
		t.Fatal(err)
	}
	extra, err := client.SplitBlock(rex.SplitRequest{SessionID: sid, WindowID: created.Window.ID, AnchorBlock: created.LeadBlock.ID, Direction: "right", Label: "editor"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CloseTask("team"); err == nil || len(client.Blocks) != 3 {
		t.Fatalf("closed tab with editor: %v", err)
	}
	_ = client.CloseBlock(extra.ID)
	_ = client.CloseBlock(worker.Block.ID)
	if err := s.CloseTask("team"); err != nil {
		t.Fatal(err)
	}
	reg, err := state.Snapshot(paths.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	task := reg.Tasks["team"]
	if task.Status != state.TaskStatusClosed || !task.Panes[1].Closed || len(task.ResumablePanes(false)) != 1 || len(task.ResumablePanes(true)) != 2 {
		t.Fatalf("incorrect snapshot: %+v", task)
	}
}

func TestForceDeleteRetainsRexTabAndNeverReusesHistory(t *testing.T) {
	root, paths, client, s, _, file := setupMixedTeam(t)
	ses, _ := client.CreateSession("dev", root)
	_, launcher, _ := client.CreateWindow(ses.ID, "shell", root, nil, nil)
	before, err := s.StartWithOptions(launcher.ID, root, nil, StartOptions{TeamFile: file, NoBoard: true, TaskName: "tx"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteTask("tx", false); err == nil {
		t.Fatal("deleted active task")
	}
	if _, err := s.DeleteTask("tx", true); err != nil {
		t.Fatal(err)
	}
	reg, err := state.Snapshot(paths.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	if reg.Tasks["tx"] != nil || !reg.Agents[before[0].ID].Released || reg.NextTaskID("tx") == "tx" || len(client.Blocks) != 1 {
		t.Fatalf("unexpected force delete: %+v", reg)
	}
}

func TestInspectTaskProbesOnlyItsOwnSession(t *testing.T) {
	root, paths, client, s, _, file := setupMixedTeam(t)
	var closed string
	for _, name := range []string{"a", "b"} {
		session, _ := client.CreateSession(name, root)
		win, launcher, _ := client.CreateWindow(session.ID, "shell", root, nil, nil)
		if _, err := s.StartWithOptions(launcher.ID, root, nil, StartOptions{TeamFile: file, NoBoard: true, TaskName: name}); err != nil {
			t.Fatal(err)
		}
		if name == "b" {
			closed = win.ID
		}
	}
	_ = client.CloseWindow(closed)
	probe := &failingRex{splitRecorder: client}
	s.Client = probe
	selected, online, err := s.InspectTask("a", session.DiscoverOptions{CodexHome: t.TempDir()})
	if err != nil || !online || selected.ID != "a" || probe.lists != 1 {
		t.Fatal(err, online, selected, probe.lists)
	}
	reg, err := state.Snapshot(paths.StateDir)
	if err != nil || reg.Tasks["b"].Status != state.TaskStatusActive {
		t.Fatal("updated unrelated task", err)
	}
}

func TestSpawnStartsDiscoveryWindowBeforeSplit(t *testing.T) {
	root, paths, client, sched, _, file := setupMixedTeam(t)
	rec, err := paths.RegisterProject(root)
	if err != nil {
		t.Fatal(err)
	}
	ses, _ := client.CreateSession("dev", root)
	win, launcher, _ := client.CreateWindow(ses.ID, "tab", root, nil, nil)
	if _, err := sched.StartWithOptions(launcher.ID, root, nil, StartOptions{TaskName: "tx", NoBoard: true, TeamFile: file}); err != nil {
		t.Fatal(err)
	}
	var splitAt time.Time
	sched.Client = &failingRex{splitRecorder: client, onSplit: func(_ int, req rex.SplitRequest) (rex.Block, error) {
		splitAt = time.Now()
		return client.SplitBlock(req)
	}}
	if _, err := sched.SpawnMember(rec, SpawnOptions{SessionID: ses.ID, WindowID: win.ID, TaskSlug: "tx", Member: "reviewer"}); err != nil {
		t.Fatal(err)
	}
	reg, err := state.Snapshot(paths.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	if got := reg.Tasks["tx"].Panes[1].StartedAt; got.IsZero() || got.After(splitAt) {
		t.Fatalf("discovery starts at %v, split was requested at %v", got, splitAt)
	}
}

func TestInspectOneTaskConsidersOtherOpenCodePanes(t *testing.T) {
	root, paths, _, sched, _, _ := setupMixedTeam(t)
	start := time.Now().UTC().Add(-time.Minute)
	if err := state.Update(paths.StateDir, func(reg *state.Registry) error {
		for _, id := range []string{"a", "b"} {
			reg.Tasks[id] = &state.Task{ID: id, Name: id, Root: root, WorkDir: root, Status: state.TaskStatusClosed, ClosedAt: start.Add(time.Minute),
				Panes: []state.TaskPane{{Alias: "@lead", Lead: true, BlockID: id, StartedAt: start, Harness: "opencode"}}}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	queries := 0
	opts := session.DiscoverOptions{OpenCodeList: func() ([]byte, error) {
		queries++
		return []byte(fmt.Sprintf(`[{"id":"only","directory":%q,"created":%d}]`, root, start.Add(time.Second).UnixMilli())), nil
	}}
	task, _, err := sched.InspectTask("a", opts)
	if err != nil || task.Panes[0].AgentSessionID != "" {
		t.Fatal("ambiguous match on a single inspection", task, err)
	}
	all, _, err := sched.ReconcileTasks(opts)
	if err != nil || len(all) != 2 || queries != 2 {
		t.Fatal(all, queries, err)
	}
	for _, task := range all {
		if task.Panes[0].AgentSessionID != "" {
			t.Fatal("ambiguous conversation claimed during reconciliation", task)
		}
	}
}

func TestProjectSessionFollowsSuccessfulTaskPlanning(t *testing.T) {
	root, paths, client, s, _, _ := setupMixedTeam(t)
	rec, err := paths.RegisterProject(root)
	if err != nil {
		t.Fatal(err)
	}
	projectTeam := paths.ProjectTeamFilePath(rec.Key)
	if err := os.WriteFile(projectTeam, []byte("---\nlead: missing\n---\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateTask(rec, "", "one", false); err == nil {
		t.Fatal("accepted invalid team")
	}
	if err := os.Remove(projectTeam); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateTask(rec, "different", "two", false); err == nil {
		t.Fatal("accepted unmanaged session")
	}
	if sessions, err := client.ListSessions(); err != nil || len(sessions) != 0 {
		t.Fatal("created project sessions before validation", sessions, err)
	}
	res, err := s.CreateTask(rec, "", "valid", false)
	if err != nil || res.Window.SessionID == "" {
		t.Fatal(res, err)
	}
	another, err := s.CreateTask(rec, "", "next", false)
	if err != nil || another.Window.SessionID != res.Window.SessionID {
		t.Fatal("did not reuse project session", another, err)
	}
}

func TestProjectTasksCompareActiveNamesIndependentlyFromIDs(t *testing.T) {
	root, paths, client, s, _, _ := setupMixedTeam(t)
	rec, err := paths.RegisterProject(root)
	if err != nil {
		t.Fatal(err)
	}
	create := func(name string) TaskResult {
		t.Helper()
		res, err := s.CreateTask(rec, "", name, false)
		if err != nil || res.TaskID == "" {
			t.Fatalf("create %q: %v, %v", name, res, err)
		}
		return res
	}
	first, second := create("搜索功能"), create("回归测试")
	if first.TaskID == second.TaskID || first.Window.ID == second.Window.ID {
		t.Fatalf("shared identity: %s, %s", first.TaskID, second.TaskID)
	}
	duplicate := func(name string) {
		t.Helper()
		count := len(client.Windows)
		if _, err := s.CreateTask(rec, "", name, false); err == nil || !strings.Contains(err.Error(), "already active") || len(client.Windows) != count {
			t.Fatalf("opened duplicate task %q: %v", name, err)
		}
	}
	duplicate(" 回归测试 ")
	if _, err := s.RenameTask(state.ExactTask(second.TaskID), "Apply"); err != nil {
		t.Fatal(err)
	}
	duplicate("APPLY")
	if got := create("回归测试"); got.TaskID == second.TaskID {
		t.Fatalf("reused renamed task ID %s", got.TaskID)
	}
}
