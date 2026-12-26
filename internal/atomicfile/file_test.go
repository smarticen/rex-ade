package atomicfile

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func TestCreateConcurrent(t *testing.T) {
	file := filepath.Join(t.TempDir(), "new", "document")
	const count = 16
	var wg sync.WaitGroup
	winners := make(chan string, count)
	for i := range count {
		wg.Go(func() {
			data := strings.Repeat(fmt.Sprintf("%02d", i), 5000)
			created, err := Create(file, []byte(data))
			if err != nil {
				t.Errorf("create: %v", err)
				return
			}
			if created {
				winners <- data
			}
			if got, err := os.ReadFile(file); err != nil || len(got) != len(data) {
				t.Errorf("incomplete file: %d bytes, %v", len(got), err)
			}
		})
	}
	wg.Wait()
	close(winners)
	if n := len(winners); n != 1 {
		t.Fatalf("created %d times", n)
	}
	if got, err := os.ReadFile(file); err != nil || string(got) != <-winners {
		t.Fatalf("wrong winner, err=%v", err)
	}
	info, err := os.Stat(file)
	if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0600) {
		t.Fatalf("permissions: %v %v", info, err)
	}
	if entries, err := os.ReadDir(filepath.Dir(file)); err != nil || len(entries) != 1 {
		t.Fatalf("temporary files left behind: %v, %v", entries, err)
	}
}

func TestReplaceSymlink(t *testing.T) {
	dir := t.TempDir()
	if err := Replace(dir, nil); err == nil {
		t.Fatal("replaced directory")
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink("target", link); err != nil {
		t.Skip(err)
	}
	if _, err := Create(link, nil); err == nil {
		t.Fatal("created over a dangling symlink")
	}
	if err := Replace(link, nil); err == nil {
		t.Fatal("replaced dangling symlink")
	}
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("old"), 0640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(target, 0640); err != nil {
		t.Fatal(err)
	}
	if ok, err := Create(link, []byte("ignored")); err != nil || ok {
		t.Fatalf("create: %v %v", ok, err)
	}
	if err := Replace(link, []byte("new")); err != nil {
		t.Fatal(err)
	}
	if dest, err := os.Readlink(link); err != nil || dest != "target" {
		t.Fatalf("link: %q, %v", dest, err)
	}
	info, err := os.Stat(target)
	if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0640) {
		t.Fatalf("lost mode: %v, %v", info, err)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "new" {
		t.Fatalf("target: %q, %v", data, err)
	}
}
