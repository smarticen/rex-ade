package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProjectsRegistryRoundTrip(t *testing.T) {
	base := t.TempDir()
	paths := NewPaths(filepath.Join(base, "config"), filepath.Join(base, "state"))

	projects, err := paths.ListProjects()
	if err != nil || len(projects) != 0 || projects == nil {
		t.Fatalf("ListProjects() on missing file = (%+v, %v), want empty non-nil slice", projects, err)
	}

	zetaRoot := filepath.Join(base, "zeta")
	alphaRoot := filepath.Join(base, "alpha")
	for _, root := range []string{zetaRoot, alphaRoot} {
		if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	zeta, err := paths.RegisterProject(zetaRoot)
	if err != nil {
		t.Fatalf("RegisterProject(zeta) failed: %v", err)
	}
	alpha, err := paths.RegisterProject(alphaRoot)
	if err != nil {
		t.Fatalf("RegisterProject(alpha) failed: %v", err)
	}

	projects, err = paths.ListProjects()
	if err != nil {
		t.Fatalf("ListProjects failed: %v", err)
	}
	if len(projects) != 2 || projects[0].Root != alphaRoot || projects[1].Root != zetaRoot {
		t.Fatalf("ListProjects() = %+v, want records sorted by root [%s %s]", projects, alphaRoot, zetaRoot)
	}
	if projects[0].Key != alpha.Key || projects[0].SessionLabel != SessionLabel(alphaRoot) || len(projects[0].Repos) != 1 || projects[0].Repos[0] != "." {
		t.Fatalf("unexpected alpha record: %+v", projects[0])
	}
	if projects[1].Key != zeta.Key || projects[1].Root != zetaRoot {
		t.Fatalf("unexpected zeta record: %+v", projects[1])
	}

	// Registering the same project again replaces the record instead of duplicating it.
	if _, err := paths.RegisterProject(alphaRoot); err != nil {
		t.Fatalf("re-register alpha failed: %v", err)
	}
	if projects, err = paths.ListProjects(); err != nil || len(projects) != 2 {
		t.Fatalf("after re-register ListProjects() = (%+v, %v)", projects, err)
	}

	// Removing an unknown key is a no-op.
	if err := paths.RemoveProject("does-not-exist"); err != nil {
		t.Fatalf("RemoveProject(missing key) = %v", err)
	}
	if projects, err = paths.ListProjects(); err != nil || len(projects) != 2 {
		t.Fatalf("ListProjects after no-op remove = (%+v, %v)", projects, err)
	}

	if err := paths.RemoveProject(alpha.Key); err != nil {
		t.Fatalf("RemoveProject(%s) = %v", alpha.Key, err)
	}
	projects, err = paths.ListProjects()
	if err != nil || len(projects) != 1 || projects[0].Key != zeta.Key {
		t.Fatalf("after removing alpha ListProjects() = (%+v, %v)", projects, err)
	}

	// Removing the same key twice stays a no-op.
	if err := paths.RemoveProject(alpha.Key); err != nil {
		t.Fatalf("second RemoveProject(%s) = %v", alpha.Key, err)
	}

	if err := paths.RemoveProject(zeta.Key); err != nil {
		t.Fatalf("RemoveProject(%s) = %v", zeta.Key, err)
	}
	if projects, err = paths.ListProjects(); err != nil || len(projects) != 0 || projects == nil {
		t.Fatalf("after removing all ListProjects() = (%+v, %v)", projects, err)
	}

	// Removing from a missing projects.json is a no-op.
	fresh := NewPaths(filepath.Join(base, "fresh-config"), filepath.Join(base, "fresh-state"))
	if err := fresh.RemoveProject("anything"); err != nil {
		t.Fatalf("RemoveProject on missing file = %v", err)
	}
}

func TestProjectsRegistryInvalidJSON(t *testing.T) {
	base := t.TempDir()
	paths := NewPaths(filepath.Join(base, "config"), filepath.Join(base, "state"))
	if err := os.MkdirAll(paths.ConfigDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.ProjectsFile, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := paths.ListProjects(); err == nil {
		t.Fatal("ListProjects() expected error for invalid JSON")
	}
	if err := paths.RemoveProject("anything"); err == nil {
		t.Fatal("RemoveProject() expected error for invalid JSON")
	}
}
