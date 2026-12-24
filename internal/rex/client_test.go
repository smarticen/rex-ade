package rex

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestMockClientLifecycle(t *testing.T) {
	mc := NewMockClient()
	s, err := mc.CreateSession("proj:demo", "/tmp/demo")
	if err != nil {
		t.Fatal(err)
	}
	w, lead, err := mc.CreateWindow(s.ID, "task:auth", "/tmp/demo", []string{"codex"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := mc.SendText(lead.ID, "hello", true); err != nil {
		t.Fatal(err)
	}
	out, err := mc.CaptureBlock(lead.ID)
	if err != nil || out != "hello" {
		t.Fatalf("CaptureBlock() = %q, err=%v", out, err)
	}
	if err := mc.CloseWindow(w.ID); err != nil {
		t.Fatal(err)
	}
	if blocks, _ := mc.ListBlocks(s.ID, ""); len(blocks) != 0 {
		t.Fatalf("expected 0 blocks after CloseWindow, got %d", len(blocks))
	}
}

func TestCLIContract(testingContext *testing.T) {
	if runtime.GOOS == "windows" {
		testingContext.Skip("POSIX fixture")
	}
	path := filepath.Join(testingContext.TempDir(), "rex")
	script := `#!/bin/sh
case "$*" in
 "block inspect -s block:1 block:1 --json") echo '{"session_id":"session:1","block":{"block_id":"block:1","window_id":"window:1","label":"@dev"}}';;
 "block call -s session:1 -b block:1 program_status") echo '{"records":[{"state":"idle"}]}';;
 "send -b block:1 --submit") test "$(cat)" = 'single input';;
 "run --json -s session:1 --cwd /tmp --shell=none -w window:1 --split below --label @dev --focus=false "*" -- codex") echo '{"block_ids":["block:1"]}';;
 *) exit 1;;
esac
`
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		testingContext.Fatal(err)
	}
	client := CLIClient{Bin: path}
	block, err := client.SplitBlock(SplitRequest{WindowID: "window:1", SessionID: "session:1", Cwd: "/tmp", Label: "@dev", Direction: "down", Command: []string{"codex"}})
	if err != nil {
		testingContext.Fatal(err)
	}
	live, err := client.GetBlock(block.ID)
	if err != nil || live.ProgramStatus != StatusIdle || live.Label != block.Label {
		testingContext.Fatal(live, err)
	}
	if err := client.SendText(block.ID, "single input", true); err != nil {
		testingContext.Fatal(err)
	}
	if readStatus([]byte(`[{"state":"idle"},{"state":"working"}]`)) != StatusUnknown {
		testingContext.Fatal("ambiguous status")
	}
}
