package layout

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/smarticen/rex-ade/internal/state"
)

// Never use the caller's repository, global Git identity, templates or hooks.
func newTestRepository(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git is not installed")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_COUNT", "0")
	t.Setenv("GIT_TEMPLATE_DIR", home)
	for _, key := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_CONFIG_PARAMETERS", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES"} {
		if old, ok := os.LookupEnv(key); ok {
			key, old := key, old
			t.Cleanup(func() { _ = os.Setenv(key, old) })
			if err := os.Unsetenv(key); err != nil {
				t.Fatal(err)
			}
		}
	}
	repo := filepath.Join(t.TempDir(), "test repo")
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	testGit(t, repo, "init", "-q")
	testGit(t, repo, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-q", "--allow-empty", "-m", "base")
	return repo
}

func testGit(t *testing.T, repo string, args ...string) {
	t.Helper()
	if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
}

func TestWorktreeOwnershipAndBranch(t *testing.T) {
	repo := newTestRepository(t)
	path, err := ensureGitWorktree(repo, "change")
	if err != nil {
		t.Fatal(err)
	}
	if err := verifySavedWorktree(path); err != nil {
		t.Fatal(err)
	}
	userFile := filepath.Join(path, "unsaved")
	if err := os.WriteFile(userFile, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	again, err := ensureGitWorktree(repo, "change")
	if err != nil || again != path {
		t.Fatal(again, err)
	}
	testGit(t, path, "checkout", "-q", "-b", "user")
	if _, err = ensureGitWorktree(repo, "change"); err == nil {
		t.Fatal("reused a checkout on another branch")
	}
	if data, err := os.ReadFile(userFile); err != nil || string(data) != "keep" {
		t.Fatalf("lost local changes: %s, %v", data, err)
	}
	for _, name := range []string{"", ".", "..", "../elsewhere", "a/b", "a\\b"} {
		if _, err := ensureGitWorktree(repo, name); err == nil {
			t.Errorf("accepted name %q", name)
		}
	}
}

func TestWorktreeRejectsUnrelatedDirectoryAndRepository(t *testing.T) {
	repo := newTestRepository(t)
	dir := filepath.Join(repo, ".worktrees", "occupied")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := verifySavedWorktree(dir); err == nil {
		t.Fatal("accepted non-worktree directory")
	}
	testGit(t, dir, "init", "-q")
	if err := verifySavedWorktree(dir); err == nil {
		t.Fatal("accepted another repository")
	}
	if _, err := ensureGitWorktree(repo, "occupied"); err == nil {
		t.Fatal("replaced another repository")
	}
}

func TestMemberWorktreesDoNotCollide(t *testing.T) {
	repo := newTestRepository(t)
	a, b := memberWorktreeName("change", "@qa_dev"), memberWorktreeName("change", "@qa-dev")
	if a == b || a != memberWorktreeName("change", "@qa_dev") || a == memberWorktreeName("change-qa", "@dev") {
		t.Fatalf("unstable or colliding worktrees: %s %s", a, b)
	}
	first, err := ensureGitWorktree(repo, a)
	if err != nil {
		t.Fatal(err)
	}
	second, err := ensureGitWorktree(repo, b)
	if err != nil || sameDirectory(first, second) {
		t.Fatal(first, second, err)
	}
}

func TestWorktreeRejectsRedirectedPaths(t *testing.T) {
	repo := newTestRepository(t)
	target, err := ensureGitWorktree(repo, "beta")
	if err != nil {
		t.Fatal(err)
	}
	alpha := filepath.Join(repo, ".worktrees", "alpha")
	if err := os.Symlink(target, alpha); err != nil {
		t.Skip(err)
	}
	if err := verifySavedWorktree(alpha); err == nil {
		t.Fatal("accepted a link to a sibling worktree")
	}
	if err := os.Remove(alpha); err != nil {
		t.Fatal(err)
	}
	testGit(t, repo, "worktree", "move", target, alpha)
	if err := verifySavedWorktree(alpha); err == nil {
		t.Fatal("accepted another task's branch at the saved path")
	}

	other := newTestRepository(t)
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(other, ".worktrees")); err != nil {
		t.Fatal(err)
	}
	if _, err := ensureGitWorktree(other, "feature"); err == nil {
		t.Fatal("created worktree through a redirected parent")
	}
	if _, err := os.Stat(filepath.Join(outside, "feature")); !os.IsNotExist(err) {
		t.Fatalf("created files outside the repository: %v", err)
	}
}

func TestLeadIsolatedInSubrepositoryKeepsWorkspaceBase(t *testing.T) {
	_, paths, client, s, _, file := setupMixedTeam(t)
	repo := newTestRepository(t)
	root := filepath.Dir(repo)
	doc, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	spec := strings.Replace(string(doc), "role: Lead", "role: Lead\n    repo: test repo\n    worktree: isolated", 1)
	if err := os.WriteFile(file, []byte(spec), 0600); err != nil {
		t.Fatal(err)
	}
	ses, _ := client.CreateSession("demo", root)
	_, anchor, _ := client.CreateWindow(ses.ID, "tab", root, nil, nil)
	if _, err := s.StartWithOptions(anchor.ID, root, []string{"coder"}, StartOptions{TaskName: "multi", TeamFile: file, NoBoard: true}); err != nil {
		t.Fatal(err)
	}
	reg, err := state.Snapshot(paths.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	task := reg.Tasks["multi"]
	if task.WorkDir != root || task.Panes[1].WorkDir != root || filepath.Dir(task.Panes[0].WorkDir) != filepath.Join(repo, ".worktrees") {
		t.Fatal(task)
	}
	if err := verifySavedWorktree(task.Panes[0].WorkDir); err != nil {
		t.Fatal(err)
	}
}
