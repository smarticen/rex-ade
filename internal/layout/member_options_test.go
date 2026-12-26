package layout

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/smarticen/rex-ade/internal/state"
)

func TestAllRolesUseConfiguredRepositories(t *testing.T) {
	root, paths, client, sched, _, file := setupMixedTeam(t)
	for _, name := range []string{"api", "web"} {
		if err := os.MkdirAll(filepath.Join(root, name, ".git"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	doc, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	spec := strings.NewReplacer("role: Lead", "role: Lead\n    repo: api", "role: Coder", "role: Coder\n    repo: web").Replace(string(doc))
	if err := os.WriteFile(file, []byte(spec), 0600); err != nil {
		t.Fatal(err)
	}
	rec, err := paths.RegisterProject(root)
	if err != nil {
		t.Fatal(err)
	}
	ses, _ := client.CreateSession("demo", root)
	window, anchor, _ := client.CreateWindow(ses.ID, "tab", root, nil, nil)
	_, err = sched.StartWithOptions(anchor.ID, root, []string{"@coder"}, StartOptions{TaskName: "multi", TeamFile: file, NoBoard: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sched.SpawnMember(rec, SpawnOptions{SessionID: ses.ID, WindowID: window.ID, Member: "reviewer"}); err != nil {
		t.Fatal(err)
	}
	snap, err := state.Snapshot(paths.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	task := snap.Tasks["multi"]
	if task.WorkDir != root || len(task.Panes) != 3 || len(client.requests) != 3 {
		t.Fatal(task)
	}
	for i, want := range []string{filepath.Join(root, "api"), filepath.Join(root, "web"), root} {
		if got := task.Panes[i]; got.WorkDir != want || client.requests[i].Cwd != want || snap.Agents[got.BlockID].WorkDir != want {
			t.Fatalf("role %s: recorded %s, launched %s, want %s", got.Alias, got.WorkDir, client.requests[i].Cwd, want)
		}
	}
}

func TestReuseDoesNotPretendToApplyNewFlags(t *testing.T) {
	root, paths, client, sched, _, file := setupMixedTeam(t)
	rec, err := paths.RegisterProject(root)
	if err != nil {
		t.Fatal(err)
	}
	ses, _ := client.CreateSession("demo", root)
	window, anchor, _ := client.CreateWindow(ses.ID, "tab", root, nil, nil)
	started, err := sched.StartWithOptions(anchor.ID, root, []string{"@coder"}, StartOptions{TaskName: "reuse", TeamFile: file, NoBoard: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, opts := range []SpawnOptions{
		{Permission: "readonly"}, {Reasoning: "unsupported"}, {Reasoning: "high"}, {Model: "other"},
		{Repo: "other"}, {Repo: "../parent"}, {Lifecycle: "ephemeral"},
	} {
		opts.SessionID, opts.WindowID, opts.Member = ses.ID, window.ID, "coder"
		if res, err := sched.SpawnMember(rec, opts); err == nil || res.Reused {
			t.Fatalf("accepted incompatible override %+v", opts)
		}
	}
	res, err := sched.SpawnMember(rec, SpawnOptions{SessionID: ses.ID, WindowID: window.ID, Member: "coder", Permission: "full", Reasoning: "medium"})
	if err != nil || !res.Reused || res.Block.ID != started[1].ID || len(client.requests) != 2 {
		t.Fatal(res, err)
	}
}

func TestRestoreRechecksSavedRepositoryBeforeCreatingSession(t *testing.T) {
	for _, scenario := range []string{"moved", "other-repo", "redirected", "legacy-lead", "valid"} {
		t.Run(scenario, func(t *testing.T) {
			root, paths, client, sched, _, _ := setupMixedTeam(t)
			api, web := filepath.Join(root, "api"), filepath.Join(root, "web")
			for _, dir := range []string{api, web} {
				if err := os.MkdirAll(filepath.Join(dir, ".git"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			lead := state.TaskPane{Alias: "@lead", Lead: true, Harness: "codex", Repo: "api", WorkDir: api}
			switch scenario {
			case "moved", "redirected":
				if err := os.Rename(api, api+"-old"); err != nil {
					t.Fatal(err)
				}
				if scenario == "redirected" {
					if err := os.Symlink(web, api); err != nil {
						t.Skip(err)
					}
				}
			case "other-repo":
				lead.WorkDir = web
			case "legacy-lead":
				lead.WorkDir = root
			}
			if err := state.Update(paths.StateDir, func(reg *state.Registry) error {
				reg.Tasks["saved"] = &state.Task{
					ID: "saved", Root: root, WorkDir: root, Status: state.TaskStatusClosed,
					Panes: []state.TaskPane{lead},
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			res, err := sched.ResumeTask(ResumeOptions{TaskQuery: "saved", NewTab: true, Fresh: true})
			if scenario == "valid" || scenario == "legacy-lead" {
				if err != nil {
					t.Fatal(err)
				}
				wantRepo := "api"
				if scenario == "legacy-lead" {
					wantRepo = ""
				}
				if p := res.Task.Panes[0]; p.Repo != wantRepo || p.WorkDir != lead.WorkDir || client.BlockCwds[p.BlockID] != lead.WorkDir {
					t.Fatalf("unexpected restored repository: %+v, cwd %s", p, client.BlockCwds[p.BlockID])
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "repository") || len(client.Sessions) != 0 || len(client.Blocks) != 0 || len(contextFiles(t, paths)) != 0 {
				t.Fatalf("bad checkout reached launch: %+v, %v", res, err)
			}
		})
	}
}
