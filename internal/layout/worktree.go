package layout

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/team"
)

// Dots keep member paths outside the hyphen-only task slug namespace. The
// suffix distinguishes aliases such as @foo_bar and @foo-bar after slugging.
func memberWorktreeName(task, alias string) string {
	sum := sha256.Sum256([]byte(task + "\x00" + alias))
	return fmt.Sprintf("member.%s.%s.%x", config.SanitizeSlug(task), config.SanitizeSlug(alias), sum[:6])
}

func ensureGitWorktree(repoRoot, slug string) (string, error) {
	if slug == "" || slug == "." || slug == ".." || strings.ContainsAny(slug, "/\\") {
		return "", fmt.Errorf("invalid worktree name %q", slug)
	}
	dir := filepath.Join(repoRoot, ".worktrees", slug)
	branch := "ade/" + slug
	if _, err := os.Stat(dir); err == nil {
		if err := verifySavedWorktree(dir); err != nil {
			return "", err
		}
		return dir, nil
	} else if !os.IsNotExist(err) {
		return "", err
	}
	if err := checkWorktreePath(dir); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0755); err != nil {
		return "", err
	}
	args := []string{"-C", repoRoot, "worktree", "add", "-b", branch, dir}
	if err := exec.Command("git", "-C", repoRoot, "show-ref", "--verify", "--quiet", "refs/heads/"+branch).Run(); err == nil {
		args = []string{"-C", repoRoot, "worktree", "add", dir, branch}
	}
	if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
		return "", fmt.Errorf("git worktree add: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return dir, nil
}

// A symlink to a sibling worktree has the same Git common directory.
// Check both path components before creating or reusing a managed tree.
func checkWorktreePath(dir string) error {
	for _, path := range []string{filepath.Dir(dir), dir} {
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("expected a directory without symlinks at %s", path)
		}
	}
	return nil
}

// Older snapshots store the actual path, including the old member naming
// scheme. Always verify ownership before reusing a saved isolated directory.
func verifySavedWorktree(dir string) error {
	if filepath.Base(filepath.Dir(dir)) != ".worktrees" {
		return nil
	}
	if err := checkWorktreePath(dir); err != nil {
		return err
	}
	repo := filepath.Dir(filepath.Dir(dir))
	top, err := gitPath(dir, "--show-toplevel")
	if err != nil || !sameDirectory(dir, top) || sameDirectory(dir, repo) {
		return fmt.Errorf("invalid existing worktree %s", dir)
	}
	rootGit, err := gitPath(repo, "--git-common-dir")
	if err != nil {
		return err
	}
	childGit, err := gitPath(dir, "--git-common-dir")
	if err != nil || !sameDirectory(rootGit, childGit) {
		return fmt.Errorf("worktree %s does not belong to %s", dir, repo)
	}
	current, err := exec.Command("git", "-C", dir, "branch", "--show-current").Output()
	branch := "ade/" + filepath.Base(dir)
	if err != nil || strings.TrimSpace(string(current)) != branch {
		return fmt.Errorf("expected branch %s in worktree %s", branch, dir)
	}
	return nil
}

func gitPath(dir, arg string) (string, error) {
	out, err := exec.Command("git", "-C", dir, "rev-parse", arg).Output()
	if err != nil {
		return "", fmt.Errorf("inspect Git directory %s: %w", dir, err)
	}
	value := strings.TrimSpace(string(out))
	if !filepath.IsAbs(value) {
		value = filepath.Join(dir, value)
	}
	return value, nil
}

func sameDirectory(a, b string) bool {
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && x.IsDir() && y.IsDir() && os.SameFile(x, y)
}

func roleRepository(rec config.ProjectRecord, name string) (string, error) {
	if name == "" || name == "." {
		return rec.Root, nil
	}
	if !slices.Contains(rec.Repos, name) {
		return "", fmt.Errorf("unknown repository %q", name)
	}
	repo := filepath.Join(rec.Root, name)
	if info, err := os.Lstat(repo); err != nil || !info.IsDir() {
		return "", fmt.Errorf("repository %q is unavailable", name)
	}
	return repo, nil
}

// A saved path must still point to the selected repository or one of its
// managed checkouts. A different valid repository is not interchangeable.
func verifyRoleDirectory(repo, dir, alias string) error {
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return fmt.Errorf("working directory for %s is unavailable: %s", alias, dir)
	}
	if dir == repo {
		return nil
	}
	if filepath.Dir(dir) != filepath.Join(repo, ".worktrees") {
		return fmt.Errorf("working directory for %s does not match repository %s: %s", alias, repo, dir)
	}
	return verifySavedWorktree(dir)
}

// roleDirectory applies the same repository and checkout rules to the lead,
// preselected teammates and teammates spawned later.
func roleDirectory(rec config.ProjectRecord, base, task, alias string, m team.Member) (string, error) {
	repo, err := roleRepository(rec, m.Repo)
	if err != nil {
		return "", err
	}
	if m.Worktree == "isolated" {
		if repo == rec.Root && (len(rec.Repos) != 1 || rec.Repos[0] != ".") {
			return "", fmt.Errorf("select a Git repository for %s's isolated worktree", alias)
		}
		return ensureGitWorktree(repo, memberWorktreeName(task, alias))
	}
	dir := base
	if repo != rec.Root {
		dir = repo
	}
	if err := verifyRoleDirectory(repo, dir, alias); err != nil {
		return "", err
	}
	return dir, nil
}
