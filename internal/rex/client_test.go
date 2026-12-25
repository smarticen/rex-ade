package rex

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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
	origDelay := sendSubmitDelay
	sendSubmitDelay = 0
	defer func() { sendSubmitDelay = origDelay }()

	tmp := testingContext.TempDir()
	path := filepath.Join(tmp, "rex")
	pasteLog := filepath.Join(tmp, "paste.json")
	callLog := filepath.Join(tmp, "calls.log")
	script := `#!/bin/sh
echo "$*" >> ` + callLog + `
case "$*" in
 "block inspect -s block:1 block:1 --json") echo '{"session_id":"session:1","block":{"block_id":"block:1","window_id":"window:1","label":"@dev"}}';;
 "block call -s session:1 -b block:1 program_status") echo '{"records":[{"state":"idle"}]}';;
 "api call -s block:1 block.event -") cat > ` + pasteLog + `;;
 "send-key -b block:1 enter") ;;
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
	rawPaste, err := os.ReadFile(pasteLog)
	if err != nil {
		testingContext.Fatal(err)
	}
	var req blockEventRequest
	if err := json.Unmarshal(rawPaste, &req); err != nil {
		testingContext.Fatalf("invalid paste JSON %q: %v", string(rawPaste), err)
	}
	if req.BlockID != "block:1" || req.Event.Type != "paste" || req.Event.Payload.Text != "single input" {
		testingContext.Fatalf("unexpected paste event payload: %+v", req)
	}
	calls, err := os.ReadFile(callLog)
	if err != nil {
		testingContext.Fatal(err)
	}
	if !strings.Contains(string(calls), "api call -s block:1 block.event -\nsend-key -b block:1 enter\n") {
		testingContext.Fatalf("expected paste followed by send-key enter, got calls:\n%s", string(calls))
	}
	if readStatus([]byte(`[{"state":"idle"},{"state":"working"}]`)) != StatusUnknown {
		testingContext.Fatal("ambiguous status")
	}
}

func TestCLISendTextPasteJSON(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	origDelay := sendSubmitDelay
	sendSubmitDelay = 0
	defer func() { sendSubmitDelay = origDelay }()

	tmp := t.TempDir()
	path := filepath.Join(tmp, "rex")
	pasteLog := filepath.Join(tmp, "paste.json")
	callLog := filepath.Join(tmp, "calls.log")
	script := `#!/bin/sh
echo "$*" >> ` + callLog + `
case "$*" in
 "api call -s block:42 block.event -") cat > ` + pasteLog + `;;
 "send-key -b block:42 enter") ;;
 *) echo "unexpected args: $*" >&2; exit 1;;
esac
`
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	client := CLIClient{Bin: path}
	longMsg := `[rex-ade msg=m_123 from=@coder reply_cmd="rex-ade reply m_123 <text>"] 已完成 "引号"、'单引号'、反斜杠 C:\tmp\a\b、符号 <&> 以及长段正文：` + strings.Repeat("中文测试1234567890", 40)

	if err := client.SendText("block:42", longMsg, true); err != nil {
		t.Fatalf("SendText(submit=true) failed: %v", err)
	}
	raw, err := os.ReadFile(pasteLog)
	if err != nil {
		t.Fatal(err)
	}
	var req blockEventRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		t.Fatalf("json.Unmarshal failed on %q: %v", string(raw), err)
	}
	if req.BlockID != "block:42" || req.Event.Type != "paste" || req.Event.Payload.Text != longMsg {
		t.Fatalf("paste JSON mismatch: got %+v", req)
	}
	calls, _ := os.ReadFile(callLog)
	if got := strings.TrimSpace(string(calls)); got != "api call -s block:42 block.event -\nsend-key -b block:42 enter" {
		t.Fatalf("unexpected call sequence:\n%s", got)
	}

	// submit=false sends only the paste event without send-key enter.
	if err := os.WriteFile(callLog, nil, 0644); err != nil {
		t.Fatal(err)
	}
	if err := client.SendText("block:42", "draft only", false); err != nil {
		t.Fatalf("SendText(submit=false) failed: %v", err)
	}
	calls, _ = os.ReadFile(callLog)
	if got := strings.TrimSpace(string(calls)); got != "api call -s block:42 block.event -" {
		t.Fatalf("expected only paste call when submit=false, got:\n%s", got)
	}
}

func TestCLISendTextFallbackToSend(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	origDelay := sendSubmitDelay
	sendSubmitDelay = 0
	defer func() { sendSubmitDelay = origDelay }()

	tmp := t.TempDir()
	path := filepath.Join(tmp, "rex-old")
	sendLog := filepath.Join(tmp, "send.txt")
	callLog := filepath.Join(tmp, "calls.log")
	script := `#!/bin/sh
echo "$*" >> ` + callLog + `
case "$*" in
 "api call -s block:9 block.event -")
   echo "unknown api method: block.event" >&2
   exit 1
   ;;
 "send -b block:9")
   cat > ` + sendLog + `
   ;;
 "send-key -b block:9 enter")
   ;;
 *)
   echo "unexpected args: $*" >&2
   exit 1
   ;;
esac
`
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	client := CLIClient{Bin: path}
	body := `回退消息 "quoted" & plain`
	if err := client.SendText("block:9", body, true); err != nil {
		t.Fatalf("SendText fallback failed: %v", err)
	}
	gotBody, err := os.ReadFile(sendLog)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotBody) != body {
		t.Fatalf("fallback send stdin = %q, want %q", string(gotBody), body)
	}
	calls, err := os.ReadFile(callLog)
	if err != nil {
		t.Fatal(err)
	}
	wantCalls := "api call -s block:9 block.event -\nsend -b block:9\nsend-key -b block:9 enter"
	if got := strings.TrimSpace(string(calls)); got != wantCalls {
		t.Fatalf("unexpected fallback call order:\ngot:\n%s\nwant:\n%s", got, wantCalls)
	}

	// If both block.event and fallback send fail, send-key enter must NOT be called.
	failPath := filepath.Join(tmp, "rex-fail")
	failLog := filepath.Join(tmp, "fail-calls.log")
	failScript := `#!/bin/sh
echo "$*" >> ` + failLog + `
exit 1
`
	if err := os.WriteFile(failPath, []byte(failScript), 0700); err != nil {
		t.Fatal(err)
	}
	failClient := CLIClient{Bin: failPath}
	if err := failClient.SendText("block:9", body, true); err == nil {
		t.Fatal("expected error when both block.event and fallback send fail")
	}
	failCalls, _ := os.ReadFile(failLog)
	if strings.Contains(string(failCalls), "send-key") {
		t.Fatalf("expected send-key not to run after fallback failure, got:\n%s", string(failCalls))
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

func TestCLIResizePane(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	path := filepath.Join(t.TempDir(), "rex")
	script := `#!/bin/sh
case "$*" in
 'api call -s session:1 session.resize_pane {"after_block_id":"block:2","before_block_id":"block:1","direction":"horizontal","ratio":0.16,"session_id":"session:1"}')
   echo '{"revision":2}'
   ;;
 *)
   echo "unexpected args: $*" >&2
   exit 1
   ;;
esac
`
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	client := CLIClient{Bin: path}
	if err := client.ResizePane("session:1", "horizontal", "block:1", "block:2", 0.16); err != nil {
		t.Fatalf("ResizePane failed: %v", err)
	}
	for _, tc := range []struct {
		name, sid, dir, before, after string
		ratio                         float64
	}{
		{"empty session", "", "horizontal", "b1", "b2", 0.2},
		{"empty before", "s1", "horizontal", "", "b2", 0.2},
		{"empty after", "s1", "horizontal", "b1", "", 0.2},
		{"same blocks", "s1", "horizontal", "b1", "b1", 0.2},
		{"bad direction", "s1", "left", "b1", "b2", 0.2},
		{"ratio zero", "s1", "horizontal", "b1", "b2", 0},
		{"ratio one", "s1", "horizontal", "b1", "b2", 1},
	} {
		if err := client.ResizePane(tc.sid, tc.dir, tc.before, tc.after, tc.ratio); err == nil {
			t.Errorf("%s: expected error", tc.name)
		}
	}
}
