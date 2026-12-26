package rex

import (
	"testing"
	"time"
)

func TestStatusRecordRequiresOneConsistentPane(t *testing.T) {
	target := Block{ID: "b", SessionID: "s"}
	for _, raw := range []string{
		`null`, `{}`, `{"records":null}`, `[]`, `[null]`,
		`[{"state":"idle"},{"status":"idle"}]`,
		`[{"state":"done","status":"working"}]`,
		`[{"state":"idle","updated_at":"broken"}]`,
		`[{"state":"new","updated_at":"2026-01-01T00:00:00Z"}]`,
		`[{"state":"idle","block_id":"other"}]`,
		`{"session_id":"other","records":[{"state":"done"}]}`,
	} {
		if status, at := statusRecord([]byte(raw), target); status != StatusUnknown || !at.IsZero() {
			t.Errorf("%s gave %s, %v", raw, status, at)
		}
	}
	raw := `{"block_id":"b","records":[{"session_id":"s","status":"idle","updated_at":"2026-01-01T00:00:00Z"}]}`
	if status, at := statusRecord([]byte(raw), target); status != StatusIdle || !at.Equal(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("legacy status gave %s, %v", status, at)
	}
}

func TestIncompleteSessionViews(t *testing.T) {
	for _, raw := range []string{
		`{}`,
		`{"session_id":"other","windows":[]}`,
		`{"windows":[{"window_id":"w"}]}`,
		`{"windows":[{"window_id":"w","layers":[{}]}]}`,
		`{"active_window_id":"gone","windows":[{"window_id":"w","layers":[]}]}`,
		`{"windows":[{"window_id":"w","layers":[]},{"window_id":"other","layers":[]}]}`,
		`{"active_window_id":"w","windows":[{"window_id":"w","layers":[]},{"window_id":"w","layers":[]}]}`,
		`{"windows":[{"window_id":"w","layers":[{"kind":"floating","layer_id":"l","blocks":[]}]}]}`,
		`{"windows":[{"window_id":"w","layers":[{"kind":"floating","layer_id":"l","blocks":[{}]}]}]}`,
		`{"windows":[{"window_id":"w","layers":[{"kind":"floating","layer_id":"l","blocks":[{"block_id":"b"},{"block_id":"b"}]}]}]}`,
	} {
		if layers, err := floatingLayers([]byte(raw), "s", ""); err == nil || layers != nil {
			t.Errorf("accepted view %s", raw)
		}
	}
	if layers, err := floatingLayers([]byte(`{"windows":[{"window_id":"w","layers":[]}]}`), "s", ""); err != nil || layers == nil || len(layers) != 0 {
		t.Fatalf("valid empty layers %v, %v", layers, err)
	}
}

func TestCLIIdentitiesAndScopedLists(t *testing.T) {
	c, _ := fixtureCLI(t, `printf '%s' "$RESPONSE"`)
	reply := func(raw string) { t.Setenv("RESPONSE", raw) }
	reply(`{"sessions":[{"session_id":"s","label":"demo"}]}`)
	if got, err := c.ListSessions(); err != nil || len(got) != 1 || got[0] != (Session{ID: "s", Label: "demo"}) {
		t.Fatal(got, err)
	}
	reply(`[{"id":"w"}]`)
	if got, err := c.ListWindows("s"); err != nil || len(got) != 1 || got[0] != (Window{ID: "w", SessionID: "s"}) {
		t.Fatal(got, err)
	}
	reply(`{"blocks":[{"block_id":"b"}]}`)
	if got, err := c.ListBlocks("s", "w"); err != nil || len(got) != 1 || got[0] != (Block{ID: "b", SessionID: "s", WindowID: "w", ProgramStatus: StatusUnknown}) {
		t.Fatal(got, err)
	}
	for _, raw := range []string{
		`{"blocks":null}`,
		`{"session_id":"other","blocks":[]}`,
		`[{"id":"b"},{"block_id":"b"}]`,
		`[{"id":"b","block_id":"other"}]`,
		`[{"block_id":"b","window_id":"elsewhere"}]`,
		`[{"label":"@lead"}]`,
	} {
		reply(raw)
		if blocks, err := c.ListBlocks("s", "w"); err == nil || blocks != nil {
			t.Errorf("accepted blocks %s", raw)
		}
	}
	for _, raw := range []string{
		`{"session_id":"s","block":{"block_id":"b"}}`,
		`{"session_id":"s","block":{"block_id":"other","window_id":"w"}}`,
		`{"session_id":"s","block":{"block_id":"b","window_id":"w","session_id":"other"}}`,
	} {
		reply(raw)
		if _, err := c.InspectBlock("b"); err == nil {
			t.Errorf("accepted pane %s", raw)
		}
	}
}

func TestCLICreationReplies(t *testing.T) {
	c, _ := fixtureCLI(t, `printf '%s' "$RESPONSE"`)
	reply := func(raw string) { t.Setenv("RESPONSE", raw) }
	for _, raw := range []string{"s\n", `"s"`, `{"session_id":"s","initial_windows":[]}`} {
		reply(raw)
		if got, err := c.CreateSession("demo", "/tmp"); err != nil || got != (Session{ID: "s", Label: "demo"}) {
			t.Fatal(got, err)
		}
	}
	for _, raw := range []string{"", "s\nother", `{"id":"s","session_id":"other"}`} {
		reply(raw)
		if _, err := c.CreateSession("demo", "/tmp"); err == nil {
			t.Errorf("accepted session %s", raw)
		}
	}
	reply(`{"window_id":"w","block_ids":["b"],"revision":24}`)
	got, pane, err := c.CreateWindow("s", "demo", "/tmp", nil, nil)
	if err != nil || got != (Window{ID: "w", SessionID: "s", Label: "demo"}) || pane != (Block{ID: "b", SessionID: "s", WindowID: "w"}) {
		t.Fatal(got, pane, err)
	}
	for _, raw := range []string{
		`{"window_id":"other","block_ids":["b"]}`,
		`{"block_id":"b","block_ids":["other"]}`,
		`{"block_ids":["b","other"]}`,
		`{"block_ids":[""]}`,
	} {
		reply(raw)
		if _, err := c.SplitBlock(SplitRequest{SessionID: "s", WindowID: "w", Direction: "right"}); err == nil {
			t.Errorf("accepted split %s", raw)
		}
	}
	reply(`{"layer_id":"l","block_ids":["b","b"]}`)
	if _, err := c.CreateLayer(LayerRequest{SessionID: "s"}); err == nil {
		t.Fatal("accepted duplicate layer blocks")
	}
}
