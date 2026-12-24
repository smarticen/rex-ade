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

func TestCLISplitAnchorAndRatioFallback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	path := filepath.Join(t.TempDir(), "rex")
	script := `#!/bin/sh
case "$*" in
 "run --json -s session:1 --cwd /tmp --shell=none -w window:1 -b anchor:1 --split left --ratio 22 --label workflow --focus=false "*" -- rex-ade board")
   echo '{"block_ids":["block:2"]}'
   ;;
 *)
   exit 1
   ;;
esac
`
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	client := CLIClient{Bin: path}
	blk, err := client.SplitBlock(SplitRequest{
		SessionID:   "session:1",
		WindowID:    "window:1",
		AnchorBlock: "anchor:1",
		Direction:   "left",
		Ratio:       22,
		Label:       "workflow",
		Cwd:         "/tmp",
		Command:     []string{"rex-ade", "board"},
	})
	if err != nil || blk.ID != "block:2" {
		t.Fatalf("expected block:2, got %+v err=%v", blk, err)
	}

	fallbackPath := filepath.Join(t.TempDir(), "rex-old")
	fallbackScript := `#!/bin/sh
case "$*" in
 *"--ratio"*)
   echo "unknown flag: --ratio" >&2
   exit 2
   ;;
 "run --json -s session:1 --cwd /tmp --shell=none -w window:1 -b anchor:1 --split left --label workflow --focus=false "*" -- rex-ade board")
   echo '{"block_ids":["block:3"]}'
   ;;
 *)
   exit 1
   ;;
esac
`
	if err := os.WriteFile(fallbackPath, []byte(fallbackScript), 0700); err != nil {
		t.Fatal(err)
	}
	oldClient := CLIClient{Bin: fallbackPath}
	blk, err = oldClient.SplitBlock(SplitRequest{
		SessionID:   "session:1",
		WindowID:    "window:1",
		AnchorBlock: "anchor:1",
		Direction:   "left",
		Ratio:       22,
		Label:       "workflow",
		Cwd:         "/tmp",
		Command:     []string{"rex-ade", "board"},
	})
	if err != nil || blk.ID != "block:3" {
		t.Fatalf("expected fallback block:3, got %+v err=%v", blk, err)
	}
}
