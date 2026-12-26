package board

import (
	"path/filepath"
	"time"

	"github.com/fsnotify/fsnotify"
)

// Watch directories, not file descriptors: registry and team updates can be
// atomic renames. The polling fallback also covers missing directories.
type fileWatch struct {
	watcher  *fsnotify.Watcher
	events   <-chan fsnotify.Event
	errors   <-chan error
	registry string
	files    map[string]bool
	timer    *time.Timer
	due      <-chan time.Time
}

func newWatch(opts CollectOptions) *fileWatch {
	w := &fileWatch{}
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return w
	}
	w.watcher, w.events, w.errors = watcher, watcher.Events, watcher.Errors
	if dir := opts.Paths.StateDir; dir != "" {
		w.registry = filepath.Join(dir, "registry.json")
	}
	w.update([]string{opts.TeamFile})
	return w
}

func (w *fileWatch) update(teamFiles []string) {
	if w.watcher == nil {
		return
	}
	dirs := map[string]bool{}
	w.files = map[string]bool{}
	for _, path := range append([]string{w.registry}, teamFiles...) {
		if path == "" {
			continue
		}
		if file, err := filepath.Abs(path); err == nil {
			w.files[file] = true
			dirs[filepath.Dir(file)] = true
		}
	}
	for _, dir := range w.watcher.WatchList() {
		if !dirs[dir] {
			_ = w.watcher.Remove(dir)
		}
		delete(dirs, dir)
	}
	for dir := range dirs {
		_ = w.watcher.Add(dir)
	}
}

func (w *fileWatch) matches(e fsnotify.Event) bool {
	return e.Op&(fsnotify.Write|fsnotify.Create|fsnotify.Remove|fsnotify.Rename) != 0 && w.files[filepath.Clean(e.Name)]
}

func (w *fileWatch) deferReload() {
	const delay = 100 * time.Millisecond
	if w.timer == nil {
		w.timer = time.NewTimer(delay)
	} else {
		w.timer.Reset(delay)
	}
	w.due = w.timer.C
}

func (w *fileWatch) close() {
	if w.timer != nil {
		w.timer.Stop()
	}
	if w.watcher != nil {
		_ = w.watcher.Close()
	}
}
