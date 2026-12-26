package state

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestConcurrentTransactionsPreserveEveryWriter(t *testing.T) {
	dir := t.TempDir()
	const count = 16
	begin := make(chan struct{})
	done := make(chan error, count)
	for i := range count {
		go func(i int) {
			<-begin
			key := fmt.Sprintf("project-%02d", i)
			err := Update(dir, func(r *Registry) error {
				r.Sessions[key] = "session-" + key
				r.Tasks[key] = &Task{ID: key, Status: TaskStatusClosed}
				return nil
			})
			if err == nil {
				var r *Registry
				r, err = Snapshot(dir)
				if err == nil && (r.Tasks[key] == nil || len(r.Tasks) != len(r.Sessions)) {
					err = fmt.Errorf("incomplete snapshot after %s", key)
				}
			}
			done <- err
		}(i)
	}
	close(begin)
	for range count {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	got, err := Snapshot(dir)
	if err != nil || len(got.Sessions) != count || len(got.Tasks) != count {
		t.Fatal(got, err)
	}
}

func TestRejectedWritesLeaveLastGoodSnapshotIntact(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "registry.json")
	if err := Update(dir, func(r *Registry) error { r.Sessions["repo"] = "existing"; return nil }); err != nil {
		t.Fatal(err)
	}
	read := func() []byte {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	before := read()
	failed := errors.New("do not commit")
	if err := Update(dir, func(r *Registry) error { delete(r.Sessions, "repo"); return failed }); !errors.Is(err, failed) {
		t.Fatal(err)
	}
	if err := Update(dir, func(r *Registry) error { r.Agents["missing"] = nil; return nil }); err == nil {
		t.Fatal("saved invalid record")
	}
	if err := Write(path, func() {}); err == nil {
		t.Fatal("unexpected encoder success")
	}
	if !bytes.Equal(before, read()) {
		t.Fatal("failed transaction damaged existing registry")
	}
	if names, err := filepath.Glob(filepath.Join(dir, ".ade-*")); err != nil || len(names) != 0 {
		t.Fatal("temporary files leaked", names, err)
	}
}

func TestDamagedStateReleasesLockWithoutRepairingOnDisk(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "registry.json")
	bad := []byte("{\"Agents\":{},\"Sessions\":{\"root\":\"invalid-\xff\"}}")
	if err := os.WriteFile(path, bad, 0600); err != nil {
		t.Fatal(err)
	}
	if err := Update(dir, func(*Registry) error { t.Fatal("entered invalid transaction"); return nil }); err == nil {
		t.Fatal("accepted corrupted input")
	}
	if raw, err := os.ReadFile(path); err != nil || !bytes.Equal(raw, bad) {
		t.Fatal("rewrote corrupted state", err)
	}
	if err := Write(path, legacyRegistry()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	r, err := OpenContext(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
}

func TestOperationLockNamesAndNonblockingRetry(t *testing.T) {
	root := t.TempDir()
	release, err := LockOperation(root, "layout")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if unlock, ok, err := TryLockOperation(root, "layout"); err != nil || ok || unlock != nil {
		t.Fatal("busy lock was available", ok, err)
	}
	manager, ok, err := TryLockOperation(root, "manager")
	if err != nil || !ok {
		t.Fatal(err, ok)
	}
	defer manager()
	release()
	retry, ok, err := TryLockOperation(root, "layout")
	if err != nil || !ok {
		t.Fatal(err, ok)
	}
	retry()
}
