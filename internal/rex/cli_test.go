package rex

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// Record only the arguments of an isolated test executable, including cases
// where the adapter must stop before Rex receives any command.
func fixtureCLI(t *testing.T, body string) (*CLIClient, func() string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	path := filepath.Join(t.TempDir(), "fake rex")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$0.calls\"\n" + body + "\n"
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return &CLIClient{Bin: path}, func() string {
		t.Helper()
		raw, err := os.ReadFile(path + ".calls")
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return string(raw)
	}
}

func TestFocusSessionTargetsOneApp(t *testing.T) {
	const (
		inspect   = "block inspect -s pane pane --json\n"
		list      = "client ls --json\n"
		selectApp = "-C app1 do session.select session_id=target\n"
		app       = `{"client_id":"app1","info":{"kind":"app"},"connection_state":"connected"}`
		cli       = `{"client_id":"cli","info":{"kind":"cli"},"connection_state":"connected"}`
		gone      = `{"client_id":"app2","info":{"kind":"app"},"connection_state":"disconnected"}`
		other     = `{"id":"app2","info":{"kind":"app"},"connection_state":"connected"}`
	)
	for _, tc := range []struct {
		name, block, client, session, reply, want string
		fail                                      bool
	}{
		{"same session", "pane", "app1", "current", "", inspect, false},
		{"explicit app", "pane", "app1", "target", "", inspect + selectApp, false},
		{"one connected app", "", "", "target", `{"clients":[` + cli + "," + gone + "," + app + `]}`, list + selectApp, false},
		{"legacy array", "", "", "target", "[" + other + "]", list + "-C app2 do session.select session_id=target\n", false},
		{"no connected app", "", "", "target", "[" + cli + "," + gone + "]", list, true},
		{"ambiguous", "", "", "target", "[" + app + "," + other + "]", list, true},
		{"missing id", "", "", "target", `[{"info":{"kind":"app"},"connection_state":"connected"}]`, list, true},
		{"missing clients", "", "", "target", `{"clients":null}`, list, true},
		{"invalid client", "", "-v", "target", "", "", true},
		{"invalid block", "pane\n", "app1", "target", "", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("REX_BLOCK", tc.block)
			t.Setenv("REX_CLIENT", tc.client)
			t.Setenv("CLIENTS", tc.reply)
			c, calls := fixtureCLI(t, `case "$1" in
block) echo '{"session_id":"current","block":{"block_id":"pane","window_id":"tab"}}' ;;
client) printf '%s' "$CLIENTS" ;;
-C) exit 0 ;;
*) exit 1 ;;
esac`)
			err := c.FocusSession(tc.session)
			if (err != nil) != tc.fail || calls() != tc.want {
				t.Fatalf("FocusSession returned %v, calls %q, want %q", err, calls(), tc.want)
			}
		})
	}
}

func TestFocusWindowPropagatesTabFailure(t *testing.T) {
	c, calls := fixtureCLI(t, "exit 1")
	if err := c.FocusWindow("s", "w"); err == nil || calls() != "window focus -s s w\n" {
		t.Fatalf("err %v, calls %q", err, calls())
	}
}

func TestUnsafeArgumentsStopBeforeCLI(t *testing.T) {
	c, calls := fixtureCLI(t, "exit 0")
	_, capture := c.CaptureBlock("")
	_, create := c.CreateSession("--help", "/tmp")
	_, _, window := c.CreateWindow("s", "-A", "/tmp", nil, nil)
	_, layer := c.CreateLayer(LayerRequest{SessionID: "s", Env: map[string]string{"X=Y": "1"}})
	_, cwd := c.CreateLayer(LayerRequest{SessionID: "s", Cwd: "/tmp\x00"})
	_, _, launch := c.CreateWindow("s", "a", "/tmp", []string{"test", "x\x00"}, nil)
	_, blocks := c.ListBlocks("s", "--all")
	_, inspect := c.InspectBlock(" ")
	for operation, err := range map[string]error{
		"capture": capture, "session": create, "window": window, "layer": layer, "launch": launch, "cwd": cwd,
		"list": blocks, "inspect": inspect, "focusSession": c.FocusSession(""),
		"wait": c.WaitBlock("-A"), "closeBlock": c.CloseBlock("block\n"),
		"closeWindow": c.CloseWindow("--help"), "rename": c.SetBlockLabel("b", "--json"),
		"focusWindow": c.FocusWindow("s", ""), "focusBlock": c.FocusBlock("-A", "b"),
		"raise": c.RaiseLayer("s", ""), "minimize": c.SetLayerState("s", "-h", "minimized", false),
		"paste": c.SendText("-b", "x", false), "payload": c.SendText("b", "\xff", false),
		"resize": c.ResizePane("s", "horizontal", " b", "other", 0.5),
	} {
		if err == nil {
			t.Errorf("%s accepted invalid arguments", operation)
		}
	}
	for _, req := range []SplitRequest{
		{SessionID: "s", Direction: "left"},
		{SessionID: "s", WindowID: "w", Direction: "--help"},
		{SessionID: "s", WindowID: "w", Direction: "right", Ratio: 100},
		{SessionID: "s", WindowID: "w", Direction: "right", AnchorBlock: "-A"},
	} {
		if _, err := c.SplitBlock(req); err == nil {
			t.Errorf("accepted split %+v", req)
		}
	}
	if got := calls(); got != "" {
		t.Fatalf("unexpected commands %q", got)
	}
}

func TestCLICancellation(t *testing.T) {
	c, calls := fixtureCLI(t, "exit 0")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	stopped := c.WithContext(ctx)
	_, list := stopped.ListSessions()
	_, submit := stopped.SubmitText("b", "text")
	for _, err := range []error{list, submit, stopped.WaitBlock("b")} {
		if !errors.Is(err, context.Canceled) {
			t.Errorf("expected cancellation, got %v", err)
		}
	}
	if got := calls(); got != "" {
		t.Fatalf("canceled call ran %q", got)
	}
	if err := c.WaitBlock("b"); err != nil || calls() != "wait b\n" {
		t.Fatalf("original client affected: %v, calls %q", err, calls())
	}

	worker, _ := fixtureCLI(t, "exec /bin/sleep 2")
	deadline, stop := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer stop()
	if err := worker.WithContext(deadline).WaitBlock("b"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("running wait returned %v", err)
	}
}

func TestPasteFallbackRequiresExplicitRejection(t *testing.T) {
	const paste = "api call -s pane block.event -\n"
	for _, tc := range []struct{ diagnostic, want string }{
		{"unknown method", paste},
		{"unknown method: other", paste},
		{"transport error: unknown api method: block.event", paste},
		{"connection reset\nunknown api method: block.event", paste},
		{`Error: unknown command "api" for "rex"`, paste + "send -b pane\n"},
		{"rpc error: code = Unimplemented desc = unknown method: block.event", paste + "send -b pane\n"},
	} {
		t.Run(tc.diagnostic, func(t *testing.T) {
			c, calls := fixtureCLI(t, `printf '%s\n' "$DIAG" >&2
exit 1`)
			t.Setenv("DIAG", tc.diagnostic)
			if err := c.SendText("pane", "body", true); err == nil || calls() != tc.want {
				t.Fatalf("err %v, calls %q, want %q", err, calls(), tc.want)
			}
		})
	}
}

func TestFailedProbeClearsStaleStatus(t *testing.T) {
	c, _ := fixtureCLI(t, "exit 1")
	got := c.WithStatus(Block{ID: "b", SessionID: "s", ProgramStatus: StatusIdle, StatusTime: time.Now()})
	if got.ProgramStatus != StatusUnknown || !got.StatusTime.IsZero() {
		t.Fatalf("stale status survived failed probe %+v", got)
	}
}

func TestLaunchEnvForwardsPathsWithoutSourceIdentity(t *testing.T) {
	for _, key := range []string{"REX_BLOCK", "REX_CLIENT", "REX_SESSION", "REX_ADE_TASK", "CODEX_THREAD_ID", "API_KEY"} {
		t.Setenv(key, "caller")
	}
	t.Setenv("REX_BIN", "./local/rex")
	t.Setenv("CODEX_HOME", "codex data")
	t.Setenv("CLAUDE_CONFIG_DIR", "local/claude")
	t.Setenv("NO_COLOR", "1")
	env := launchEnv(map[string]string{"REX_ADE_TASK": "child"})
	if env["NO_COLOR"] != "1" || env["REX_ADE_TASK"] != "child" {
		t.Fatalf("missing requested environment: %v", env)
	}
	for _, key := range []string{"REX_BIN", "CODEX_HOME", "CLAUDE_CONFIG_DIR"} {
		want, err := filepath.Abs(os.Getenv(key))
		if err != nil || env[key] != want {
			t.Fatalf("%s = %s, want %s", key, env[key], want)
		}
	}
	for key, value := range env {
		if value == "caller" {
			t.Fatalf("leaked %s", key)
		}
	}
}
