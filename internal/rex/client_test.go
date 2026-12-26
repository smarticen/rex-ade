package rex

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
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

const floatingViewJSON = `{"revision":4,"session_id":"session:1","label":"demo","active_window_id":"window:1","windows":[{"window_id":"window:1","label":"Main","focused_block_id":"block:1","layers":[{"layer_id":"layer:t1","kind":"tiled","bounds":[0,0,1,1],"layout":{"block_id":"block:1"},"blocks":[{"block_id":"block:1","label":"shell","creator_name":"com.superlogical.terminal","flavor":"com.superlogical.terminal.shell","host_id":"host:1"}]},{"layer_id":"layer:f1","kind":"floating","bounds":[0.1,0.1,0.5,0.5],"layout":{},"blocks":[{"block_id":"block:20","label":"@lead","creator_name":"com.superlogical.terminal","flavor":"com.superlogical.terminal.shell","host_id":"host:1"}]}]},{"window_id":"window:2","label":"Second","focused_block_id":"block:2","layers":[{"layer_id":"layer:f2","kind":"floating","state":"minimized","bounds":[0.2,0.2,0.6,0.6],"layout":{},"blocks":[{"block_id":"block:30","label":"@dev","creator_name":"com.superlogical.terminal","flavor":"com.superlogical.terminal.shell","host_id":"host:1"}]}]}]}`

func TestCLIFloatingLayerAndBlockCwd(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	t.Setenv("REX_BIN", "")
	t.Setenv("NO_COLOR", "")
	t.Setenv("REX_ADE_LANG", "")
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	t.Setenv("REX_ADE_STATE_DIR", "/state")
	t.Setenv("REX_ADE_CONFIG_DIR", "/config")
	t.Setenv("PATH", "/bin:/usr/bin")

	tmp := t.TempDir()
	path := filepath.Join(tmp, "rex")
	callLog := filepath.Join(tmp, "calls.log")
	newLayerLog := filepath.Join(tmp, "new_layer.json")
	focusLog := filepath.Join(tmp, "focus_block.json")
	raiseLog := filepath.Join(tmp, "raise_layer.json")
	stateLog := filepath.Join(tmp, "set_layer_state.json")
	script := `#!/bin/sh
echo "$*" >> ` + callLog + `
case "$*" in
 "api call -s session:1 session.new_layer "*)
   for last; do :; done
   printf '%s' "$last" > ` + newLayerLog + `
   echo '{"layer_id":"layer:77","block_ids":["block:88","block:89"],"revision":3}'
   ;;
 "api call -s session:2 session.new_layer "*)
   echo '{"layer_id":"layer:78","block_ids":[],"revision":4}'
   ;;
 "api call -s session:1 session.view")
   echo '` + floatingViewJSON + `'
   ;;
 "api call -s session:1 session.focus_block "*)
   for last; do :; done
   printf '%s' "$last" > ` + focusLog + `
   echo '{"revision":5}'
   ;;
 "api call -s session:1 session.raise_layer "*)
   for last; do :; done
   printf '%s' "$last" > ` + raiseLog + `
   echo '{"revision":6}'
   ;;
 "api call -s session:1 session.set_layer_state "*)
   for last; do :; done
   printf '%s' "$last" > ` + stateLog + `
   echo '{"revision":7}'
   ;;
 "block call -b block:88 process")
   echo '{"child":{"cwd":"/child"},"foreground":{"cwd":"/fg"}}'
   ;;
 "block call -b block:89 process")
   echo '{"child":{"cwd":"/child-only"},"foreground":{"cwd":""}}'
   ;;
 "block call -b block:90 process")
   echo '{"child":{"cwd":""},"foreground":{}}'
   ;;
 "block call -b block:91 process")
   echo 'not-json'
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

	layer, err := client.CreateLayer(LayerRequest{
		SessionID: "session:1",
		WindowID:  "window:1",
		Bounds:    [4]float64{0.1, 0.2, 0.5, 0.6},
		Label:     "@lead",
		Cwd:       "/repo",
		Command:   []string{"codex", "--model", "x"},
		Env:       map[string]string{"FOO": "bar", "REX_ADE_STATE_DIR": "/override-state"},
		Focus:     true,
	})
	if err != nil {
		t.Fatalf("CreateLayer failed: %v", err)
	}
	if layer.ID != "layer:77" || !reflect.DeepEqual(layer.BlockIDs, []string{"block:88", "block:89"}) {
		t.Fatalf("CreateLayer() = %+v", layer)
	}
	rawPayload, err := os.ReadFile(newLayerLog)
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		SessionID string    `json:"session_id"`
		WindowID  string    `json:"window_id"`
		Bounds    []float64 `json:"bounds"`
		Focus     bool      `json:"focus"`
		Layout    struct {
			Block struct {
				Flavor  string `json:"flavor"`
				Label   string `json:"label"`
				Options struct {
					Shell   string            `json:"shell"`
					Command []string          `json:"command"`
					Cwd     string            `json:"cwd"`
					Env     map[string]string `json:"env"`
				} `json:"options"`
			} `json:"block"`
		} `json:"layout"`
	}
	if err := json.Unmarshal(rawPayload, &payload); err != nil {
		t.Fatalf("invalid new_layer payload %q: %v", string(rawPayload), err)
	}
	if payload.SessionID != "session:1" || payload.WindowID != "window:1" || !payload.Focus {
		t.Fatalf("unexpected new_layer identity/focus: %+v", payload)
	}
	if !reflect.DeepEqual(payload.Bounds, []float64{0.1, 0.2, 0.5, 0.6}) {
		t.Fatalf("bounds = %v", payload.Bounds)
	}
	spec := payload.Layout.Block
	if spec.Flavor != "com.superlogical.terminal.shell" || spec.Label != "@lead" {
		t.Fatalf("unexpected layout block: %+v", spec)
	}
	if spec.Options.Shell != "none" || spec.Options.Cwd != "/repo" || !reflect.DeepEqual(spec.Options.Command, []string{"codex", "--model", "x"}) {
		t.Fatalf("unexpected layout options: %+v", spec.Options)
	}
	wantEnv := map[string]string{
		"REX_ADE_STATE_DIR":  "/override-state",
		"REX_ADE_CONFIG_DIR": "/config",
		"PATH":               "/bin:/usr/bin",
		"FOO":                "bar",
	}
	if !reflect.DeepEqual(spec.Options.Env, wantEnv) {
		t.Fatalf("env = %v, want %v", spec.Options.Env, wantEnv)
	}

	// Empty command/cwd/window_id are omitted while inherited env remains.
	if _, err := client.CreateLayer(LayerRequest{SessionID: "session:1", Bounds: [4]float64{0.25, 0.25, 0.5, 0.5}, Label: "solo"}); err != nil {
		t.Fatalf("CreateLayer minimal failed: %v", err)
	}
	rawMinimal, err := os.ReadFile(newLayerLog)
	if err != nil {
		t.Fatal(err)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(rawMinimal, &top); err != nil {
		t.Fatalf("invalid minimal payload %q: %v", string(rawMinimal), err)
	}
	if _, ok := top["window_id"]; ok {
		t.Fatalf("expected window_id omitted, got %s", rawMinimal)
	}
	if string(top["focus"]) != "false" {
		t.Fatalf("focus = %s, want false", top["focus"])
	}
	var layout map[string]json.RawMessage
	if err := json.Unmarshal(top["layout"], &layout); err != nil {
		t.Fatal(err)
	}
	var blockSpec map[string]json.RawMessage
	if err := json.Unmarshal(layout["block"], &blockSpec); err != nil {
		t.Fatal(err)
	}
	if string(blockSpec["label"]) != `"solo"` {
		t.Fatalf("label = %s, want solo", blockSpec["label"])
	}
	var options map[string]json.RawMessage
	if err := json.Unmarshal(blockSpec["options"], &options); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"command", "cwd"} {
		if _, ok := options[key]; ok {
			t.Fatalf("expected %s omitted, got %s", key, rawMinimal)
		}
	}
	var env map[string]string
	if err := json.Unmarshal(options["env"], &env); err != nil {
		t.Fatal(err)
	}
	minimalEnv := map[string]string{
		"REX_ADE_STATE_DIR":  "/state",
		"REX_ADE_CONFIG_DIR": "/config",
		"PATH":               "/bin:/usr/bin",
	}
	if !reflect.DeepEqual(env, minimalEnv) {
		t.Fatalf("minimal env = %v, want %v", env, minimalEnv)
	}

	// Response validation: missing blocks or session is an error.
	if _, err := client.CreateLayer(LayerRequest{SessionID: "session:2", Bounds: [4]float64{0.1, 0.1, 0.2, 0.2}}); err == nil {
		t.Fatal("expected error for empty block_ids")
	}
	if _, err := client.CreateLayer(LayerRequest{Bounds: [4]float64{0.1, 0.1, 0.2, 0.2}}); err == nil {
		t.Fatal("expected error for empty session")
	}

	layers, err := client.ListFloatingLayers("session:1", "")
	if err != nil {
		t.Fatalf("ListFloatingLayers failed: %v", err)
	}
	if len(layers) != 2 || layers[0].LayerID != "layer:f1" || layers[1].LayerID != "layer:f2" {
		t.Fatalf("ListFloatingLayers() = %+v", layers)
	}
	if layers[0].Minimized || !layers[1].Minimized {
		t.Fatalf("minimized flags = (%v, %v), want (false, true)", layers[0].Minimized, layers[1].Minimized)
	}
	firstBlock := layers[0].Blocks[0]
	if firstBlock.ID != "block:20" || firstBlock.Label != "@lead" || firstBlock.WindowID != "window:1" || firstBlock.SessionID != "session:1" {
		t.Fatalf("unexpected first floating block: %+v", firstBlock)
	}
	secondBlock := layers[1].Blocks[0]
	if secondBlock.ID != "block:30" || secondBlock.Label != "@dev" || secondBlock.WindowID != "window:2" || secondBlock.SessionID != "session:1" {
		t.Fatalf("unexpected second floating block: %+v", secondBlock)
	}
	filtered, err := client.ListFloatingLayers("session:1", "window:2")
	if err != nil || len(filtered) != 1 || filtered[0].LayerID != "layer:f2" {
		t.Fatalf("ListFloatingLayers(window:2) = (%+v, %v)", filtered, err)
	}
	none, err := client.ListFloatingLayers("session:1", "window:9")
	if err != nil || none == nil || len(none) != 0 {
		t.Fatalf("ListFloatingLayers(window:9) = (%+v, %v)", none, err)
	}
	if _, err := client.ListFloatingLayers("", ""); err == nil {
		t.Fatal("expected error for empty session")
	}

	if err := client.FocusBlock("session:1", "block:88"); err != nil {
		t.Fatalf("FocusBlock failed: %v", err)
	}
	rawFocus, err := os.ReadFile(focusLog)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(rawFocus), `{"block_id":"block:88","session_id":"session:1"}`; got != want {
		t.Fatalf("focus_block payload = %s, want %s", got, want)
	}
	if err := client.RaiseLayer("session:1", "layer:77"); err != nil {
		t.Fatalf("RaiseLayer failed: %v", err)
	}
	rawRaise, err := os.ReadFile(raiseLog)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(rawRaise), `{"layer_id":"layer:77","session_id":"session:1"}`; got != want {
		t.Fatalf("raise_layer payload = %s, want %s", got, want)
	}
	if err := client.FocusBlock("", "block:88"); err == nil {
		t.Fatal("expected FocusBlock error for empty session")
	}
	if err := client.FocusBlock("session:1", ""); err == nil {
		t.Fatal("expected FocusBlock error for empty block")
	}
	if err := client.RaiseLayer("session:1", ""); err == nil {
		t.Fatal("expected RaiseLayer error for empty layer")
	}
	if err := client.RaiseLayer("", "layer:77"); err == nil {
		t.Fatal("expected RaiseLayer error for empty session")
	}
	if err := client.SetLayerState("session:1", "layer:f2", "normal", true); err != nil {
		t.Fatalf("SetLayerState failed: %v", err)
	}
	rawState, err := os.ReadFile(stateLog)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(rawState), `{"focus":true,"layer_id":"layer:f2","session_id":"session:1","state":"normal"}`; got != want {
		t.Fatalf("set_layer_state payload = %s, want %s", got, want)
	}
	if err := client.SetLayerState("", "layer:f2", "normal", true); err == nil {
		t.Fatal("expected SetLayerState error for empty session")
	}
	if err := client.SetLayerState("session:1", "", "normal", true); err == nil {
		t.Fatal("expected SetLayerState error for empty layer")
	}
	if err := client.SetLayerState("session:1", "layer:f2", "weird", false); err == nil {
		t.Fatal("expected SetLayerState error for invalid state")
	}

	cwd, err := client.BlockCwd("block:88")
	if err != nil || cwd != "/fg" {
		t.Fatalf("BlockCwd(foreground) = (%q, %v), want /fg", cwd, err)
	}
	cwd, err = client.BlockCwd("block:89")
	if err != nil || cwd != "/child-only" {
		t.Fatalf("BlockCwd(child fallback) = (%q, %v), want /child-only", cwd, err)
	}
	cwd, err = client.BlockCwd("block:90")
	if err != nil || cwd != "" {
		t.Fatalf("BlockCwd(empty) = (%q, %v), want empty nil", cwd, err)
	}
	if cwd, err = client.BlockCwd("block:91"); err == nil || cwd != "" {
		t.Fatalf("BlockCwd(invalid JSON) = (%q, %v), want error", cwd, err)
	}
	if cwd, err = client.BlockCwd("block:99"); err == nil || cwd != "" {
		t.Fatalf("BlockCwd(CLI failure) = (%q, %v), want error", cwd, err)
	}
	if _, err = client.BlockCwd(""); err == nil {
		t.Fatal("expected BlockCwd error for empty block")
	}
}

func TestMockFloatingLayerHelpers(t *testing.T) {
	mc := NewMockClient()
	session, err := mc.CreateSession("proj:demo", "/repo")
	if err != nil {
		t.Fatal(err)
	}
	win1, _, err := mc.CreateWindow(session.ID, "task:a", "/repo", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	win2, _, err := mc.CreateWindow(session.ID, "task:b", "/repo", nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	layer1, err := mc.CreateLayer(LayerRequest{
		SessionID: session.ID,
		WindowID:  win1.ID,
		Bounds:    [4]float64{0.1, 0.1, 0.5, 0.5},
		Label:     "float-1",
		Cwd:       "/repo",
		Command:   []string{"codex"},
		Focus:     true,
	})
	if err != nil || layer1.ID == "" || len(layer1.BlockIDs) != 1 {
		t.Fatalf("CreateLayer() = (%+v, %v)", layer1, err)
	}
	block1, ok := mc.Blocks[layer1.BlockIDs[0]]
	if !ok || block1.WindowID != win1.ID || block1.SessionID != session.ID || block1.Label != "float-1" {
		t.Fatalf("created block = %+v, ok=%v", block1, ok)
	}
	layer2, err := mc.CreateLayer(LayerRequest{SessionID: session.ID, WindowID: win2.ID, Label: "float-2"})
	if err != nil || layer2.ID == "" || len(layer2.BlockIDs) != 1 {
		t.Fatalf("CreateLayer() = (%+v, %v)", layer2, err)
	}

	layers, err := mc.ListFloatingLayers(session.ID, "")
	if err != nil || len(layers) != 2 {
		t.Fatalf("ListFloatingLayers(all) = (%+v, %v)", layers, err)
	}
	if layers[0].LayerID != layer1.ID || layers[1].LayerID != layer2.ID {
		t.Fatalf("ListFloatingLayers order = %+v, want %s then %s", layers, layer1.ID, layer2.ID)
	}
	if layers[0].Blocks[0].ID != layer1.BlockIDs[0] || layers[0].Blocks[0].WindowID != win1.ID || layers[0].Blocks[0].SessionID != session.ID || layers[0].Blocks[0].Label != "float-1" {
		t.Fatalf("layer1 blocks = %+v", layers[0].Blocks)
	}
	if layers[1].Blocks[0].ID != layer2.BlockIDs[0] || layers[1].Blocks[0].WindowID != win2.ID || layers[1].Blocks[0].Label != "float-2" {
		t.Fatalf("layer2 blocks = %+v", layers[1].Blocks)
	}
	filtered, err := mc.ListFloatingLayers(session.ID, win2.ID)
	if err != nil || len(filtered) != 1 || filtered[0].LayerID != layer2.ID {
		t.Fatalf("ListFloatingLayers(win2) = (%+v, %v)", filtered, err)
	}
	if none, err := mc.ListFloatingLayers(session.ID, "window:missing"); err != nil || none == nil || len(none) != 0 {
		t.Fatalf("ListFloatingLayers(missing window) = (%+v, %v)", none, err)
	}
	if none, err := mc.ListFloatingLayers("session:missing", ""); err != nil || none == nil || len(none) != 0 {
		t.Fatalf("ListFloatingLayers(missing session) = (%+v, %v)", none, err)
	}

	if err := mc.FocusBlock(session.ID, block1.ID); err != nil || mc.FocusedBlock != block1.ID {
		t.Fatalf("FocusBlock() = %v, focused=%q", err, mc.FocusedBlock)
	}
	if err := mc.RaiseLayer(session.ID, layer1.ID); err != nil || mc.RaisedLayer != layer1.ID {
		t.Fatalf("RaiseLayer() = %v, raised=%q", err, mc.RaisedLayer)
	}
	mc.RaisedLayer = ""
	mc.FocusedBlock = ""
	if err := mc.SetLayerState(session.ID, layer2.ID, "normal", true); err != nil {
		t.Fatalf("SetLayerState() = %v", err)
	}
	if len(mc.LayerStates) != 1 || mc.LayerStates[0] != (LayerStateCall{SessionID: session.ID, LayerID: layer2.ID, State: "normal", Focus: true}) {
		t.Fatalf("LayerStates = %+v", mc.LayerStates)
	}
	if mc.RaisedLayer != layer2.ID || mc.FocusedBlock != layer2.BlockIDs[0] {
		t.Fatalf("SetLayerState(normal, focus) raised=%q focused=%q", mc.RaisedLayer, mc.FocusedBlock)
	}
	if err := mc.SetLayerState(session.ID, layer2.ID, "minimized", false); err != nil {
		t.Fatalf("SetLayerState(minimized) = %v", err)
	}
	if !mc.Layers[layer2.ID].Minimized {
		t.Fatal("expected layer2 to be marked minimized")
	}
	if err := mc.SetLayerState(session.ID, "layer:missing", "normal", false); err == nil {
		t.Fatal("expected SetLayerState error for unknown layer")
	}
	if err := mc.SetLayerState("session:other", layer2.ID, "normal", false); err == nil {
		t.Fatal("expected SetLayerState error for wrong session")
	}
	if cwd, err := mc.BlockCwd(block1.ID); err != nil || cwd != "/repo" {
		t.Fatalf("BlockCwd() = (%q, %v), want /repo", cwd, err)
	}
	if cwd, err := mc.BlockCwd(layer2.BlockIDs[0]); err != nil || cwd != "" {
		t.Fatalf("BlockCwd() = (%q, %v), want empty nil", cwd, err)
	}
	mc.BlockCwds[block1.ID] = "/repo/app"
	if cwd, err := mc.BlockCwd(block1.ID); err != nil || cwd != "/repo/app" {
		t.Fatalf("BlockCwd() = (%q, %v), want /repo/app", cwd, err)
	}

	if len(mc.LayerRequests) != 2 || mc.LayerRequests[0].Label != "float-1" || mc.LayerRequests[1].Label != "float-2" {
		t.Fatalf("LayerRequests = %+v", mc.LayerRequests)
	}

	// A layer created without a window falls back to an existing window in the session.
	layer3, err := mc.CreateLayer(LayerRequest{SessionID: session.ID, Label: "float-3"})
	if err != nil || len(layer3.BlockIDs) != 1 {
		t.Fatalf("CreateLayer(default window) = (%+v, %v)", layer3, err)
	}
	if got := mc.Blocks[layer3.BlockIDs[0]].WindowID; got != win1.ID {
		t.Fatalf("default window = %q, want %q", got, win1.ID)
	}
}

func TestResolveRexBinPrefersEnvOverride(t *testing.T) {
	t.Setenv("REX_BIN", "/custom/bin/rex")
	if got := resolveRexBin(); got != "/custom/bin/rex" {
		t.Fatalf("resolveRexBin() = %q, want REX_BIN override", got)
	}
}

func TestRexBinCandidatesIncludeKnownLocations(t *testing.T) {
	candidates := rexBinCandidates()
	joined := strings.Join(candidates, "\n")
	for _, want := range []string{
		filepath.Join(".local", "bin", "rex"),
		filepath.Join("RexServer", "Versions", "Current", "Rex Server.app", "Contents", "MacOS", "rex"),
		"/opt/homebrew/bin/rex",
		"/usr/local/bin/rex",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("candidates %v missing %q", candidates, want)
		}
	}
}
