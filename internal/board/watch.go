package board

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/fsnotify/fsnotify"
)

// RunOptions configures single-shot or live workflow board execution.
type RunOptions struct {
	Collect  CollectOptions
	Out      io.Writer
	Once     bool
	JSON     bool
	NoColor  bool
	Width    int
	Height   int
	Interval time.Duration
}

// Run renders the workflow board once or continuously watches state & team files.
func Run(ctx context.Context, opts RunOptions) error {
	out := opts.Out
	if out == nil {
		out = os.Stdout
	}
	outFile, _ := out.(*os.File)
	tty := isTerminal(outFile)
	color := tty && !opts.NoColor && os.Getenv("NO_COLOR") == ""

	resolveDims := func() (int, int) {
		w, h := opts.Width, opts.Height
		if (w <= 0 || h <= 0) && tty && outFile != nil {
			if tw, th, ok := terminalSize(outFile.Fd()); ok {
				if w <= 0 {
					w = tw
				}
				if h <= 0 {
					h = th
				}
			}
		}
		if w <= 0 {
			w = 36
		}
		return w, h
	}

	if opts.Once {
		snap := Collect(opts.Collect)
		if opts.JSON {
			enc := json.NewEncoder(out)
			enc.SetIndent("", "  ")
			return enc.Encode(snap)
		}
		w, h := resolveDims()
		_, err := io.WriteString(out, Render(snap, RenderOptions{Width: w, Height: h, Color: color}))
		return err
	}

	interval := opts.Interval
	if interval <= 0 {
		interval = 3 * time.Second
	}

	if tty {
		_, _ = io.WriteString(out, "\x1b[?1049h\x1b[?25l")
		defer func() {
			_, _ = io.WriteString(out, "\x1b[?25h\x1b[?1049l")
		}()
	}

	var eventCh <-chan fsnotify.Event
	var errCh <-chan error
	if opts.Collect.Paths.StateDir != "" || opts.Collect.Paths.TeamsDir != "" {
		if watcher, err := fsnotify.NewWatcher(); err == nil {
			defer watcher.Close()
			if opts.Collect.Paths.StateDir != "" {
				_ = os.MkdirAll(opts.Collect.Paths.StateDir, 0o700)
				_ = watcher.Add(opts.Collect.Paths.StateDir)
			}
			if opts.Collect.Paths.TeamsDir != "" {
				_ = os.MkdirAll(opts.Collect.Paths.TeamsDir, 0o755)
				_ = watcher.Add(opts.Collect.Paths.TeamsDir)
			}
			if opts.Collect.TeamFile != "" {
				tfDir := filepath.Dir(opts.Collect.TeamFile)
				if info, statErr := os.Stat(tfDir); statErr == nil && info.IsDir() {
					_ = watcher.Add(tfDir)
				}
			}
			eventCh = watcher.Events
			errCh = watcher.Errors
		}
	}

	resizeCh, stopResize := watchResize()
	defer stopResize()

	lastFrame := ""
	draw := func(force bool) error {
		snap := Collect(opts.Collect)
		if opts.JSON {
			data, err := json.Marshal(snap)
			if err != nil {
				return err
			}
			frame := string(data) + "\n"
			if !force && frame == lastFrame {
				return nil
			}
			lastFrame = frame
			_, err = io.WriteString(out, frame)
			return err
		}
		w, h := resolveDims()
		frame := Render(snap, RenderOptions{Width: w, Height: h, Color: color})
		if !force && frame == lastFrame {
			return nil
		}
		lastFrame = frame
		if tty {
			_, err := fmt.Fprintf(out, "\x1b[H\x1b[2J%s", frame)
			return err
		}
		_, err := io.WriteString(out, frame)
		return err
	}

	if err := draw(true); err != nil {
		return err
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	var debounce *time.Timer
	var debounceCh <-chan time.Time
	defer func() {
		if debounce != nil {
			debounce.Stop()
		}
	}()

	scheduleRefresh := func() {
		if debounce == nil {
			debounce = time.NewTimer(100 * time.Millisecond)
			debounceCh = debounce.C
			return
		}
		if !debounce.Stop() {
			select {
			case <-debounce.C:
			default:
			}
		}
		debounce.Reset(100 * time.Millisecond)
	}

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-eventCh:
			scheduleRefresh()
		case <-errCh:
			scheduleRefresh()
		case <-debounceCh:
			if err := draw(false); err != nil {
				return err
			}
		case <-ticker.C:
			if err := draw(false); err != nil {
				return err
			}
		case _, ok := <-resizeCh:
			if !ok {
				resizeCh = nil
				continue
			}
			if err := draw(true); err != nil {
				return err
			}
		}
	}
}
