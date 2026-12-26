package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultPathsResolveOverridesInLauncher(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("USERPROFILE", root)
	for _, name := range []string{"REX_ADE_CONFIG_DIR", "REX_ADE_STATE_DIR", "XDG_CONFIG_HOME", "XDG_STATE_HOME"} {
		t.Setenv(name, "")
	}
	check := func(cfg, st string) {
		t.Helper()
		paths, err := DefaultPaths()
		if err != nil {
			t.Fatal(err)
		}
		wantCfg, _ := filepath.Abs(cfg)
		wantState, _ := filepath.Abs(st)
		if paths != NewPaths(wantCfg, wantState) || !filepath.IsAbs(paths.ProjectsFile) || !filepath.IsAbs(paths.ContextDir) {
			t.Fatalf("paths %+v, want %s and %s", paths, wantCfg, wantState)
		}
	}
	check(filepath.Join(root, ".config", "rex-ade"), filepath.Join(root, ".local", "state", "rex-ade"))
	t.Setenv("XDG_CONFIG_HOME", "relative/config")
	t.Setenv("XDG_STATE_HOME", "relative/state")
	check("relative/config/rex-ade", "relative/state/rex-ade")
	t.Setenv("REX_ADE_CONFIG_DIR", "custom/../cfg")
	t.Setenv("REX_ADE_STATE_DIR", "custom/state")
	check("cfg", "custom/state")
	if p := NewPaths("cfg", "state"); p.ConfigDir != "cfg" || p.StateDir != "state" {
		t.Fatal("NewPaths changed explicit inputs")
	}
}

func TestRegisterProjectOnlyWritesChangedRecords(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "project")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	p := NewPaths(filepath.Join(dir, "cfg"), filepath.Join(dir, "state"))
	info := func() os.FileInfo {
		fi, err := os.Stat(p.ProjectsFile)
		if err != nil {
			t.Fatal(err)
		}
		return fi
	}
	if _, err := p.RegisterProject(""); err == nil {
		t.Fatal("accepted an empty root")
	}
	rec, err := p.RegisterProject(root)
	if err != nil {
		t.Fatal(err)
	}
	first := info()
	if _, err := p.RegisterProject(root); err != nil || !os.SameFile(first, info()) {
		t.Fatal("rewrote unchanged index", err)
	}
	if err := os.MkdirAll(filepath.Join(root, "child", ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	changed, err := p.RegisterProject(root)
	if err != nil || changed.Key != rec.Key || len(changed.Repos) != 1 || changed.Repos[0] != "child" || os.SameFile(first, info()) {
		t.Fatalf("repository change was ignored: %+v, %v", changed, err)
	}
	next := info()
	if _, err := p.RegisterProject(root); err != nil || !os.SameFile(next, info()) {
		t.Fatal("repository list forced rewrite", err)
	}
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	if got, err := p.ListProjects(); err != nil || len(got) != 1 {
		t.Fatal("missing workspace should still be removable", got, err)
	}
	if err := p.RemoveProject(rec.Key); err != nil {
		t.Fatal(err)
	}
}

func TestProjectIndexRejectsDamagedBindingsWithoutOverwriting(t *testing.T) {
	dir := t.TempDir()
	p := NewPaths(filepath.Join(dir, "cfg"), filepath.Join(dir, "state"))
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	key := ProjectKey(dir)
	cases := []string{"null", "{", `{"bad":null}`, `{"bad":{}}`, "{\"bad\":\"\xff\"}"}
	for _, r := range []ProjectRecord{
		{Key: "foreign", Root: dir},
		{Key: key, Root: filepath.Join(dir, "other")},
		{Key: key, Root: "relative"},
		{Key: key},
	} {
		b, err := json.Marshal(map[string]ProjectRecord{key: r})
		if err != nil {
			t.Fatal(err)
		}
		cases = append(cases, string(b))
	}
	for _, data := range cases {
		if err := os.WriteFile(p.ProjectsFile, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := p.ListProjects(); err == nil {
			t.Errorf("read corrupt registry %q", data)
		}
		if _, err := p.RegisterProject(dir); err == nil {
			t.Errorf("registered on corrupt registry %q", data)
		}
		if err := p.RemoveProject(key); err == nil {
			t.Errorf("removed on corrupt registry %q", data)
		}
		if raw, err := os.ReadFile(p.ProjectsFile); err != nil || !bytes.Equal(raw, []byte(data)) {
			t.Fatalf("corrupt registry overwritten: %q %v", raw, err)
		}
	}
}

func TestConcurrentProjectRegistrationAcrossStateRoots(t *testing.T) {
	root := t.TempDir()
	cfg := filepath.Join(root, "cfg")
	const n = 16
	paths := func(i int) Paths { return NewPaths(cfg, filepath.Join(root, fmt.Sprintf("state-%d", i%3))) }
	project := func(i int) string { return filepath.Join(root, fmt.Sprintf("project-%02d", i)) }
	start := make(chan struct{})
	done := make(chan error, n)
	for i := range n {
		if err := os.Mkdir(project(i), 0700); err != nil {
			t.Fatal(err)
		}
		go func(i int) {
			<-start
			p := paths(i)
			rec, err := p.RegisterProject(project(i))
			if err == nil && i%2 == 0 {
				err = p.RemoveProject(rec.Key)
			}
			if err == nil {
				_, err = p.ListProjects()
			}
			done <- err
		}(i)
	}
	close(start)
	for range n {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	got, err := paths(0).ListProjects()
	if err != nil || len(got) != n/2 {
		t.Fatal(got, err)
	}
	for i, p := range got {
		if p.Root != project(2*i+1) || p.Key != ProjectKey(p.Root) {
			t.Fatalf("lost or replaced record %+v", p)
		}
	}
}
