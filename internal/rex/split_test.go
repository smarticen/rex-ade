package rex

import (
	"strings"
	"testing"
)

func TestPaneRatioReadsOnlyMatchingTiledSplit(t *testing.T) {
	const view = `{"session_id":"s","windows":[{"window_id":"w","layers":[{"kind":"tiled","layout":{
		"split":{"direction":"horizontal","ratio":0.8,"after":{"block_id":"shell"},"before":{
			"split":{"direction":"horizontal","ratio":0.16,"before":{"block_id":"board"},"after":{
				"split":{"direction":"horizontal","ratio":0.65,"before":{"block_id":"lead"},"after":{"block_id":"helper"}}
			}}
		}}
	}}]}]}`
	c, calls := fixtureCLI(t, `printf '%s' "$VIEW"`)
	t.Setenv("VIEW", view)
	r, err := c.PaneRatio("s", "w", "board", "lead")
	if err != nil || r != .16 || calls() != "api call -s s session.view\n" {
		t.Fatalf("ratio %v, error %v, calls %q", r, err, calls())
	}
	if _, err := c.PaneRatio("s", "w", "board", "shell"); err == nil {
		t.Fatal("accepted an unrelated parent")
	}
	for _, body := range []string{
		strings.Replace(view, "tiled", "floating", 1),
		strings.ReplaceAll(view, "horizontal", "vertical"),
		strings.Replace(view, `"s"`, `"other"`, 1),
		strings.Replace(view, `"w"`, `"other"`, 1),
		"{}", "invalid",
	} {
		t.Setenv("VIEW", body)
		if _, err := c.PaneRatio("s", "w", "board", "lead"); err == nil {
			t.Fatalf("accepted unrelated or missing pane in %q", body)
		}
	}
}
