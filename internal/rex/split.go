package rex

import (
	"encoding/json"
	"fmt"
)

type splitNode struct {
	Block string `json:"block_id"`
	Split *struct {
		Direction     string
		Ratio         float64
		Before, After splitNode
	}
}

// Only report a horizontal divider with the given pane as its entire left
// side and the lead at the left edge of its right side. An unrelated parent
// divider must never be treated as the sidebar.
func (n splitNode) paneRatio(left, right string) (float64, bool) {
	s := n.Split
	if s == nil || n.Block != "" {
		return 0, false
	}
	if s.Before.Block == left && s.Before.Split == nil {
		next := s.After
		if next.Split != nil && next.Block == "" && next.Split.Direction == "horizontal" {
			next = next.Split.Before // lead followed by a worker column
		}
		return s.Ratio, s.Direction == "horizontal" && next.Block == right && next.Split == nil && s.Ratio > 0 && s.Ratio < 1
	}
	if r, ok := s.Before.paneRatio(left, right); ok {
		return r, true
	}
	return s.After.paneRatio(left, right)
}

func (client *CLIClient) PaneRatio(session, window, left, right string) (float64, error) {
	if !validID(session) || !validID(window) || !validID(left) || !validID(right) || left == right {
		return 0, fmt.Errorf("explicit window and distinct panes required")
	}
	raw, err := client.run("", "api", "call", "-s", session, "session.view")
	if err != nil {
		return 0, err
	}
	var view struct {
		Session string `json:"session_id"`
		Windows []struct {
			Window string `json:"window_id"`
			Layers []struct {
				Kind   string
				Layout splitNode
			}
		}
	}
	if err := json.Unmarshal(raw, &view); err != nil {
		return 0, err
	}
	if view.Session != session {
		return 0, fmt.Errorf("unexpected session")
	}
	for _, w := range view.Windows {
		if w.Window == window {
			for _, layer := range w.Layers {
				if layer.Kind == "tiled" {
					if r, ok := layer.Layout.paneRatio(left, right); ok {
						return r, nil
					}
				}
			}
		}
	}
	return 0, fmt.Errorf("pane divider not found")
}
