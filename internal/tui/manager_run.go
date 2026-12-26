package tui

import (
	"os"
	"time"

	"github.com/smarticen/rex-ade/internal/config"
	"github.com/smarticen/rex-ade/internal/state"
	"github.com/smarticen/rex-ade/internal/terminal"
)

func RunManager(opts ManagerOptions) (ManagerResult, error) {
	return NewManagerModel(opts).run(opts.In, opts.Out)
}

func (m *ManagerModel) run(in, out *os.File) (ManagerResult, error) {
	screen, err := terminal.Open(in, out)
	if err != nil {
		return ManagerResult{}, err
	}
	defer screen.Close()
	poll := time.NewTicker(250 * time.Millisecond)
	defer poll.Stop()
	refresh := time.NewTicker(5 * time.Second)
	defer refresh.Stop()
	return m.loop(screen.Events, poll.C, refresh.C, func() error {
		return screen.Draw(m.Render(screen.Size()))
	})
}

// The model serializes keyboard, mouse, timer and refresh events. Idle ticks
// never touch the display, and a read cannot stall input or closing the UI.
func (m *ManagerModel) loop(events <-chan Event, poll, refresh <-chan time.Time, draw func() error) (ManagerResult, error) {
	var pending <-chan refreshResult
	redraw := true
	for {
		if m.refreshRequested && pending == nil && !m.busy() {
			pending = m.startRefresh()
		}
		if redraw {
			if err := draw(); err != nil {
				return ManagerResult{}, err
			}
		}
		redraw = true
		select {
		case ev, ok := <-events:
			if !ok {
				return ManagerResult{}, nil
			}
			if result, done := m.HandleEvent(ev); done {
				return result, nil
			}
		case <-poll:
			redraw = m.navigate() || m.expireStatus()
		case <-refresh:
			redraw = m.opts.OnRefresh != nil && pending == nil && !m.busy()
			if redraw {
				m.refreshRequested = true
			}
		case result := <-pending:
			pending = nil
			m.finishRefresh(result)
		}
	}
}

// A navigation request is consumed only after the user finishes editing or
// confirming. Changing scope must never change a destructive action's target.
func (m *ManagerModel) navigate() bool {
	if m.opts.OnNavigate == nil || m.busy() {
		return false
	}
	nav, changed := m.opts.OnNavigate()
	focus, scope, root := nav.Focus, nav.Scope, nav.Root
	if !changed {
		return false
	}
	key := m.selection()
	if focus == KeepFocus {
		if root == "" || root == m.projectRoot {
			return false
		}
		m.projectRoot = root
		m.rebuild(key)
		return true
	}
	if root != "" && root != m.projectRoot {
		m.projectRoot = root
		m.indexSnapshot()
	}
	m.endInput()
	m.hitMap = hitMap{}
	m.details = false
	m.lastClickID, m.query, m.statusMsg = treeKey{}, "", ""
	m.scope = validScope(scope)
	if focus == FocusTask && nav.Reveal == "" {
		clear(m.folded)
	}
	m.filter(key)
	m.pendingReveal = ""
	m.refreshRequested = m.opts.OnRefresh != nil
	if nav.Reveal == "" {
		m.locate(focus)
	} else if !m.reveal(nav.Reveal) {
		if m.refreshRequested {
			// A read started before this request may predate a task
			// created in a different window. Wait for the new read.
			if m.refreshing {
				m.revision++
			}
			m.pendingReveal = nav.Reveal
		} else {
			m.setStatus("Selection no longer available", true)
		}
	}
	return true
}

type refreshResult struct {
	tasks    []*state.Task
	projects []config.ProjectRecord
	online   bool
	err      error
	revision uint64
}

// The buffered channel lets a pending read finish after the user quits.
// A single outstanding read serializes periodic, keyboard and mouse requests.
func (m *ManagerModel) startRefresh() <-chan refreshResult {
	m.refreshing, m.refreshRequested = true, false
	ch := make(chan refreshResult, 1)
	read, revision := m.opts.OnRefresh, m.revision
	go func() {
		tasks, projects, online, err := read()
		ch <- refreshResult{tasks, projects, online, err, revision}
	}()
	return ch
}

func (m *ManagerModel) finishRefresh(snapshot refreshResult) {
	m.refreshing = false
	if snapshot.revision != m.revision || m.busy() {
		// Discard a stale read instead of undoing a local change.
		m.refreshRequested = true
		return
	}
	m.offline = !snapshot.online
	if snapshot.err != nil {
		m.setStatus("Refresh failed: "+snapshot.err.Error(), true)
		return
	}
	m.snapshot(snapshot.tasks, snapshot.projects)
	if target := m.pendingReveal; target != "" {
		m.pendingReveal = ""
		if !m.reveal(target) {
			m.setStatus("Selection no longer available", true)
		}
	}
}
