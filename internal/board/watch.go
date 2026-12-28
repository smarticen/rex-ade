package board

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"time"

	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/terminal"
)

// RunOptions configures single-shot, streaming or interactive execution.
type RunOptions struct {
	Collect  CollectOptions
	In       *os.File
	Out      io.Writer
	Once     bool
	Sidebar  bool
	JSON     bool
	NoColor  bool
	Width    int
	Height   int
	Interval time.Duration
	OnManage func() error
}

func Run(parent context.Context, opts RunOptions) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	if opts.In == nil {
		opts.In = os.Stdin
	}
	if opts.Out == nil {
		opts.Out = os.Stdout
	}
	if cli, ok := opts.Collect.Client.(*rex.CLIClient); ok {
		opts.Collect.Client = cli.WithContext(ctx)
	}
	out, _ := opts.Out.(*os.File)
	tty := terminal.IsTerminal(out)
	r := RenderOptions{Sidebar: opts.Sidebar, Width: opts.Width, Height: opts.Height, Color: tty && !opts.NoColor && terminal.ColorEnabled()}
	if !opts.Once && !opts.JSON && tty && terminal.IsInteractive(opts.In) {
		screen, err := terminal.Open(opts.In, out)
		if err != nil {
			return err
		}
		defer screen.Close()
		opts.Collect.Sync = true
		if opts.Sidebar {
			go settleSidebar(ctx, opts.Collect)
		}
		return serve(ctx, opts, screen.Events, func(v *viewport) error {
			w, h := screen.Size()
			if opts.Width > 0 && opts.Width < w {
				w = opts.Width
			}
			if opts.Height > 0 && opts.Height < h {
				h = opts.Height
			}
			r.Width, r.Height = w, h
			return screen.Draw(v.draw(r))
		})
	}

	// No raw input or alternate screen in a stream, including --json on a TTY.
	if tty {
		if w, h, ok := terminal.TerminalSize(out.Fd()); ok {
			if r.Width <= 0 {
				r.Width = w
			}
			if r.Height <= 0 {
				r.Height = h
			}
		}
	}
	encoder := json.NewEncoder(opts.Out)
	if opts.Once {
		encoder.SetIndent("", "  ")
	}
	last := ""
	emit := func(v *viewport) error {
		if opts.JSON {
			return encoder.Encode(v.snapshot)
		}
		frame := Render(v.snapshot, r)
		if frame == last {
			return nil
		}
		last = frame
		_, err := io.WriteString(opts.Out, frame)
		return err
	}
	if opts.Once {
		return emit(&viewport{snapshot: collect(ctx, opts.Collect)})
	}
	return serve(ctx, opts, nil, emit)
}

// The event loop owns the viewport, input and output. At most one collection
// and one pending follow-up exist, regardless of the notification burst size.
func serve(ctx context.Context, opts RunOptions, input <-chan terminal.Event, draw func(*viewport) error) error {
	if opts.Interval <= 0 {
		opts.Interval = 3 * time.Second
	}
	ticker := time.NewTicker(opts.Interval)
	defer ticker.Stop()
	watch := newWatch(opts.Collect)
	defer watch.close()
	v := viewport{loading: true, canManage: opts.OnManage != nil,
		canFocus: opts.Collect.Client != nil && opts.Collect.Paths.StateDir != "" && opts.Collect.SessionID != "" && opts.Collect.WindowID != ""}
	if input != nil {
		if err := draw(&v); err != nil {
			return err
		}
	}
	if opts.Collect.GitBranch == nil {
		opts.Collect.GitBranch = branchCache(ctx)
	}
	ready := make(chan Snapshot, 1)
	completed := make(chan error, 1)
	pending, again := false, false
	reload := func() {
		if pending {
			again = true
			return
		}
		pending = true
		go func() { ready <- collect(ctx, opts.Collect) }()
	}
	reload()
	var clearNotice <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return nil
		case event, ok := <-watch.events:
			if !ok {
				watch.events = nil
			} else if watch.matches(event) {
				watch.deferReload()
			}
			continue
		case _, ok := <-watch.errors:
			if !ok {
				watch.errors = nil
			} else {
				watch.deferReload()
			}
			continue
		case <-watch.due:
			watch.due = nil
			reload()
			continue
		case <-ticker.C:
			if !pending {
				reload()
			}
			continue
		case snap := <-ready:
			pending = false
			watch.update(snap.teamFiles)
			v.show(snap)
			if again {
				again = false
				reload()
			}
		case e, ok := <-input:
			if !ok {
				return nil
			}
			switch v.input(e) {
			case quit:
				return nil
			case refresh:
				reload()
			case focus:
				if member := v.member(v.selected); member != nil {
					v.busy = true
					go func(m MemberStatus) { completed <- focusMember(ctx, opts.Collect, m) }(*member)
				}
			case manage:
				v.busy = true
				go func() { completed <- opts.OnManage() }()
			}
		case err := <-completed:
			v.busy, v.notice = false, ""
			if err != nil {
				v.notice = err.Error()
				clearNotice = time.After(4 * time.Second)
				reload()
			}
		case <-clearNotice:
			v.notice, clearNotice = "", nil
		}
		if err := draw(&v); err != nil {
			return err
		}
	}
}

// A burst of messages should not launch a git subprocess per repo per message.
// This closure belongs to one serial collection worker.
func branchCache(ctx context.Context) func(string) string {
	type entry struct {
		name  string
		until time.Time
	}
	cache := map[string]entry{}
	return func(dir string) string {
		if previous := cache[dir]; time.Now().Before(previous.until) {
			return previous.name
		}
		name := detectGitBranch(ctx, dir)
		cache[dir] = entry{name, time.Now().Add(3 * time.Second)}
		return name
	}
}
