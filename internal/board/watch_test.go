package board

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/smarticen/rex-ade/internal/terminal"
)

func TestWatchedFilesFollowTeamPrecedence(t *testing.T) {
	opts, _ := boundBoard(t)
	w := newWatch(opts)
	defer w.close()
	s := Collect(opts)
	w.update(s.teamFiles)
	paths := opts.Paths
	reg := filepath.Join(paths.StateDir, "registry.json")
	project, session := paths.ProjectTeamFilePath("project"), paths.TaskTeamFilePath("project", "stable")
	check := func(path string, op fsnotify.Op, want bool) {
		t.Helper()
		if w.matches(fsnotify.Event{Name: path, Op: op}) != want {
			t.Fatalf("%s on %s, want %v", op, path, want)
		}
	}
	check(reg, fsnotify.Create, true)
	check(project, fsnotify.Write, true)
	check(session, fsnotify.Rename, true)
	check(reg, fsnotify.Chmod, false)
	check(reg+".tmp", fsnotify.Create, false)
	check(filepath.Join(paths.StateDir, "registry.lock"), fsnotify.Write, false)
	check(paths.TaskTeamFilePath("project", "unrelated"), fsnotify.Write, false)
	opts.TeamFile = filepath.Join(t.TempDir(), "explicit.md")
	w.update(Collect(opts).teamFiles)
	check(opts.TeamFile, fsnotify.Remove, true)
	check(project, fsnotify.Write, false)
	check(session, fsnotify.Write, false)
	for range 50 {
		w.deferReload()
	}
	select {
	case <-w.due:
	case <-time.After(time.Second):
		t.Fatal("lost deferred update")
	}
}

func TestServeResponsiveDuringSlowCollection(t *testing.T) {
	opts, c := boundBoard(t)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	begin := make(chan struct{}, 8)
	allow := make(chan struct{})
	exit := make(chan struct{}, 8)
	defer close(allow)
	opts.Now = func() time.Time {
		begin <- struct{}{}
		<-allow
		exit <- struct{}{}
		return time.Now()
	}
	input := make(chan terminal.Event)
	frames := make(chan string, 64)
	done := make(chan error, 1)
	opened := make(chan struct{}, 1)
	run := RunOptions{Collect: opts, Interval: time.Hour, OnManage: func() error {
		opened <- struct{}{}
		return errors.New("unavailable")
	}}
	go func() {
		done <- serve(ctx, run, input, func(v *viewport) error {
			frames <- v.draw(RenderOptions{Width: 30, Height: 16})
			return nil
		})
	}()
	wait := func(ch <-chan struct{}, operation string) {
		t.Helper()
		select {
		case <-ch:
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for %s", operation)
		}
	}
	send := func(e terminal.Event) {
		t.Helper()
		select {
		case input <- e:
		case <-time.After(time.Second):
			t.Fatalf("blocked input %+v", e)
		}
	}
	frame := func(contains string) {
		t.Helper()
		deadline := time.After(time.Second)
		for {
			select {
			case f := <-frames:
				if strings.Contains(f, contains) {
					return
				}
			case <-deadline:
				t.Fatalf("frame missing %q", contains)
			}
		}
	}
	wait(begin, "first snapshot")
	for range 12 {
		send(terminal.Event{Rune: 'r'})
	}
	allow <- struct{}{}
	wait(exit, "first release")
	wait(begin, "coalesced follow-up")
	frame("@lead")
	if len(begin) > 0 {
		t.Fatal("overlapping refreshes")
	}
	send(terminal.Event{Rune: 'm'})
	wait(opened, "manager")
	frame("! unavailable")
	send(terminal.Event{Rune: 'j'})
	frame("› @worker")
	send(terminal.Event{Key: terminal.KeyEnter})
	frame("Opening")
	frame("↵ Focus")
	if c.FocusedBlock != "worker" {
		t.Fatalf("focused %q", c.FocusedBlock)
	}
	send(terminal.Event{Rune: 'q'})
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("quit waited on collection")
	}
	cancel()
	allow <- struct{}{}
	wait(exit, "second release")
}

type stopWriter struct {
	bytes.Buffer
	err error
}

func (w *stopWriter) Write(p []byte) (int, error) {
	n, _ := w.Buffer.Write(p)
	return n, w.err
}

func TestStreamingJSONIsPlainAndPropagatesOutputErrors(t *testing.T) {
	opts, _ := boundBoard(t)
	w := &stopWriter{err: errors.New("stop")}
	err := Run(context.Background(), RunOptions{Collect: opts, Out: w, JSON: true, Interval: time.Hour})
	if !errors.Is(err, w.err) {
		t.Fatalf("stream did not stop: %v", err)
	}
	var s Snapshot
	if err := json.Unmarshal(w.Bytes(), &s); err != nil || strings.Count(w.String(), "\n") != 1 || s.TaskSlug != "Renamed task" || strings.Contains(w.String(), "token-lead") {
		t.Fatalf("invalid stream: %v, %q", err, w.String())
	}
}
