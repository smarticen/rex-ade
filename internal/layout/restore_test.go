package layout

import (
	"reflect"
	"strings"
	"testing"

	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/session"
	"github.com/smarticen/rex-ade/internal/state"
)

func TestRestoreConcurrentConversationLinks(t *testing.T) {
	for _, tc := range []struct {
		name, planned, discovered string
		fresh, otherOwner         bool
		wantErr                   string
	}{
		{name: "only unselected pane linked"},
		{name: "same discovery", planned: "lead-chat", discovered: "lead-chat"},
		{name: "new discovery prevents fallback", discovered: "late-chat", wantErr: "changed during restore"},
		{name: "conflicting discovery", planned: "lead-chat", discovered: "late-chat", wantErr: "changed during restore"},
		{name: "explicit fresh", fresh: true, discovered: "late-chat"},
		{name: "another task claimed chat", planned: "lead-chat", otherOwner: true, wantErr: "belongs to another pane"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, paths, client, s, _, file := setupMixedTeam(t)
			home := t.TempDir()
			ses, _ := client.CreateSession("dev", root)
			win, launcher, _ := client.CreateWindow(ses.ID, "task", root, nil, nil)
			started, err := s.StartWithOptions(launcher.ID, root, []string{"@reviewer"}, StartOptions{TaskName: "tx", NoBoard: true, TeamFile: file})
			if err != nil {
				t.Fatal(err)
			}
			// Keep an individually closed slot outside the default restore set.
			_ = client.CloseBlock(started[1].ID)
			if _, _, err := s.RefreshTasks(); err != nil {
				t.Fatal(err)
			}
			_ = client.CloseWindow(win.ID)
			if _, _, err := s.RefreshTasks(); err != nil {
				t.Fatal(err)
			}
			var other string
			if tc.otherOwner {
				_, shell, _ := client.CreateWindow(ses.ID, "other", root, nil, nil)
				b, err := s.StartWithOptions(shell.ID, root, nil, StartOptions{TaskName: "other", NoBoard: true, TeamFile: file})
				if err != nil {
					t.Fatal(err)
				}
				other = b[0].ID
			}
			before, err := state.Snapshot(paths.StateDir)
			if err != nil {
				t.Fatal(err)
			}
			lead, reviewer := before.Tasks["tx"].Panes[0], before.Tasks["tx"].Panes[1]
			query := session.DiscoverOptions{CodexHome: home, ClaudeHome: home}
			var rows []session.CodexThreadRow
			query.CodexSQLiteQuery = func(string, []string, int64) ([]session.CodexThreadRow, error) {
				return rows, nil
			}
			row := func(id, token string) session.CodexThreadRow {
				return session.CodexThreadRow{ID: id, RolloutPath: writeFakeCodexRollout(t, home, id, token)}
			}
			if tc.planned != "" {
				rows = append(rows, row(tc.planned, lead.PaneToken))
			}
			_, anchor, _ := client.CreateWindow(ses.ID, "restore", root, nil, nil)
			originalFiles := contextFiles(t, paths)
			originalBlocks := len(client.Blocks)
			probe := &failingRex{splitRecorder: client}
			// Simulate another command between planning and the registry commit.
			probe.onSplit = func(_ int, req rex.SplitRequest) (rex.Block, error) {
				if tc.otherOwner {
					if ok, err := state.BindAgentSession(paths.StateDir, other, tc.planned); !ok || err != nil {
						t.Fatal(ok, err)
					}
				} else {
					rows = []session.CodexThreadRow{row("review-chat", reviewer.PaneToken)}
					if tc.discovered != "" {
						rows = append(rows, row(tc.discovered, lead.PaneToken))
					}
					got, _, err := s.InspectTask("tx", query)
					if err != nil || got.Panes[0].AgentSessionID != tc.discovered || got.Panes[1].AgentSessionID != "review-chat" {
						t.Fatal(got, err)
					}
				}
				return client.SplitBlock(req)
			}
			s.Client = probe
			result, err := s.ResumeTask(ResumeOptions{TaskQuery: "tx", CurrentBlock: anchor.ID, Here: true, Fresh: tc.fresh, SessionOpts: query})
			after, readErr := state.Snapshot(paths.StateDir)
			if readErr != nil {
				t.Fatal(readErr)
			}
			task := after.Tasks["tx"]
			if !tc.otherOwner && (!task.Panes[1].Closed || task.Panes[1].AgentSessionID != "review-chat") {
				t.Fatal("lost unselected pane's concurrent link", task.Panes[1])
			}
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("expected %q, got %v", tc.wantErr, err)
				}
				if task.Status != state.TaskStatusClosed || task.ResumeCount != 0 || len(client.Blocks) != originalBlocks ||
					client.Blocks[anchor.ID].ID == "" || !reflect.DeepEqual(contextFiles(t, paths), originalFiles) {
					t.Fatal("failed commit did not roll back the launch")
				}
				if tc.otherOwner {
					if after.Tasks["other"].Panes[0].AgentSessionID != tc.planned || task.Panes[0].AgentSessionID != "" {
						t.Fatal("lost or duplicated the other task's link")
					}
				} else if task.Panes[0].AgentSessionID != tc.discovered {
					t.Fatal("lost concurrent lead discovery")
				}
				return
			}
			if err != nil || len(result.Panes) != 1 || task.Status != state.TaskStatusActive {
				t.Fatal(result, err)
			}
			p := task.Panes[0]
			if tc.fresh || tc.planned == "" {
				if p.PaneToken == lead.PaneToken || p.AgentSessionID != "" || result.Panes[0].ResumedChat {
					t.Fatal("expected a new lead chat", p)
				}
			} else if p.AgentSessionID != tc.planned || !result.Panes[0].ResumedChat {
				t.Fatal("matching concurrent discovery should remain valid", p)
			}
		})
	}
}
