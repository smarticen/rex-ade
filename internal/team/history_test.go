package team

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/smarticen/rex-ade/internal/config"
)

func historyFixture(t *testing.T) (config.Paths, string, string) {
	t.Helper()
	root := t.TempDir()
	p := config.NewPaths(filepath.Join(root, "config"), filepath.Join(root, "state"))
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	file := p.ProjectTeamFilePath("project-123456")
	return p, SnapshotKey(p, file), file
}

func requireFile(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || string(data) != want {
		t.Fatalf("read %s: %v\ngot %q\nwant %q", path, err, data, want)
	}
}

func TestRecordAndUndoPreserveSourceAndPermissions(t *testing.T) {
	p, key, file := historyFixture(t)
	if err := os.WriteFile(file, []byte(handwrittenTeam), 0600); err != nil {
		t.Fatal(err)
	}
	stamp := time.Unix(1580000000, 0)
	if err := os.Chtimes(file, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	tm, err := Load(file)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := RecordSnapshot(p, key, file, tm); err != nil {
			t.Fatal(err)
		}
	}
	if err := SaveWithSnapshot(p, key, file, tm); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(file)
	if err != nil || !info.ModTime().Equal(stamp) {
		t.Fatalf("validation or no-op save touched source: %v, %v", info, err)
	}
	snaps, err := ListSnapshots(p, key)
	if err != nil || len(snaps) != 1 {
		t.Fatalf("duplicate snapshot: %v, %v", snaps, err)
	}
	requireFile(t, snaps[0], handwrittenTeam)

	tm.Layout.MaxPanes = 5
	if err := SaveWithSnapshot(p, key, file, tm); err != nil {
		t.Fatal(err)
	}
	next, err := Load(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := RecordSnapshot(p, key, file, next); err != nil {
		t.Fatal(err)
	}
	if err := RecordSnapshot(p, key, file, mustParse(t, handwrittenTeam)); err == nil {
		t.Fatal("stale validation succeeded")
	}
	snaps, err = ListSnapshots(p, key)
	if err != nil || len(snaps) != 2 || snaps[0] <= snaps[1] {
		t.Fatalf("unexpected history: %v, %v", snaps, err)
	}
	restored, err := Undo(p, key, file)
	if err != nil || restored != snaps[1] {
		t.Fatalf("undo restored current snapshot: %s, %v", restored, err)
	}
	requireFile(t, file, handwrittenTeam)
	info, err = os.Stat(file)
	if err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatalf("permissions changed: %v %v", info, err)
	}
	if _, err := Undo(p, key, file); err == nil {
		t.Fatal("consumed snapshot still available")
	}
}

func mustParse(t *testing.T, content string) *Team {
	t.Helper()
	tm, err := Parse(content)
	if err != nil {
		t.Fatal(err)
	}
	return tm
}

func TestConcurrentMemberEditsAreSerialized(t *testing.T) {
	p, key, file := historyFixture(t)
	if err := os.WriteFile(file, []byte(handwrittenTeam), 0600); err != nil {
		t.Fatal(err)
	}
	const n = 10
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			if err := UpdateWithSnapshot(p, key, file, func() (*Team, error) {
				tm, err := Load(file)
				if err != nil {
					return nil, err
				}
				name := fmt.Sprintf("worker-%02d", i)
				tm.Members[name] = Member{Name: name, Harness: "codex"}
				return tm, nil
			}); err != nil {
				t.Errorf("member %d: %v", i, err)
			}
		})
	}
	wg.Wait()
	tm, err := Load(file)
	if err != nil || len(tm.Members) != n+2 {
		t.Fatalf("lost a member edit: %+v %v", tm, err)
	}
	snaps, err := ListSnapshots(p, key)
	if err != nil || len(snaps) != n {
		t.Fatalf("wrong snapshot count %v: %v", snaps, err)
	}
	for i := range snaps {
		if _, err := Undo(p, key, file); err != nil {
			t.Fatal(err)
		}
		tm, err = Load(file)
		if err != nil || len(tm.Members) != n+1-i {
			t.Fatalf("undo %d skipped a revision: %+v %v", i, tm, err)
		}
	}
	requireFile(t, file, handwrittenTeam)
	if matches, err := filepath.Glob(filepath.Join(filepath.Dir(file), ".team-*")); err != nil || len(matches) > 0 {
		t.Fatalf("staged file leaked: %v / %v", matches, err)
	}
}

func TestHistoryConflictsAbortWithoutChangingTheFile(t *testing.T) {
	p, key, file := historyFixture(t)
	if err := os.WriteFile(file, []byte(handwrittenTeam), 0600); err != nil {
		t.Fatal(err)
	}
	fail := errors.New("cancel")
	if err := UpdateWithSnapshot(p, key, file, func() (*Team, error) { return nil, fail }); !errors.Is(err, fail) {
		t.Fatalf("missing cancellation: %v", err)
	}
	if err := UpdateWithSnapshot(p, key, file, func() (*Team, error) { return nil, nil }); err != nil {
		t.Fatal(err)
	}
	requireFile(t, file, handwrittenTeam)
	external := handwrittenTeam + "\n# external edit"
	err := UpdateWithSnapshot(p, key, file, func() (*Team, error) {
		return sampleTeam(), os.WriteFile(file, []byte(external), 0600)
	})
	if err == nil || !strings.Contains(err.Error(), "changed during update") {
		t.Fatalf("lost external edit: %v", err)
	}
	requireFile(t, file, external)
	if snaps, err := ListSnapshots(p, key); err != nil || len(snaps) != 0 {
		t.Fatalf("cancelled operation recorded a snapshot: %v, %v", snaps, err)
	}
}

func TestSnapshotIdentityAndLegacyFilenames(t *testing.T) {
	p, key, file := historyFixture(t)
	if key != "project-123456" || SnapshotKey(p, p.TaskTeamFilePath(key, "task-1")) != key+"--task-1" {
		t.Fatal("existing history moved")
	}
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a", "team.md"), filepath.Join(dir, "b", "team.md")
	if SnapshotKey(p, a) == SnapshotKey(p, b) {
		t.Fatal("unrelated external team files shared history")
	}
	for _, bad := range []string{"", ".", "..", "../escape", "dir\\escape"} {
		if _, err := ListSnapshots(p, bad); err == nil {
			t.Fatalf("unsafe history key %q accepted", bad)
		}
	}
	legacy := filepath.Join(p.SnapshotsDir, key, "1700000000000000000.md")
	if err := os.MkdirAll(filepath.Dir(legacy), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy, []byte(handwrittenTeam), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Undo(p, key, file); err != nil {
		t.Fatal(err)
	}
	requireFile(t, file, handwrittenTeam)
}

func TestSaveAndUndoFollowExistingLinks(t *testing.T) {
	p, _, _ := historyFixture(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "shared", "team.md")
	link := filepath.Join(dir, "linked.md")
	key := SnapshotKey(p, link)
	if err := SaveWithSnapshot(p, key, target, sampleTeam()); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := SaveWithSnapshot(p, key, link, mustParse(t, handwrittenTeam)); err != nil {
		t.Fatal(err)
	}
	requireFile(t, target, handwrittenTeam)
	if _, err := Undo(p, key, link); err != nil {
		t.Fatal(err)
	}
	requireFile(t, target, sampleTeam().Render())
	if dest, err := os.Readlink(link); err != nil || dest != target {
		t.Fatalf("lost symlink: %s, %v", dest, err)
	}
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if err := SaveWithSnapshot(p, key, link, sampleTeam()); err == nil {
		t.Fatal("overwrote dangling link")
	}
}
