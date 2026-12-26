package rex

import (
	"encoding/json"
	"fmt"
)

type layerBlockOptions struct {
	Shell   string            `json:"shell"`
	Command []string          `json:"command,omitempty"`
	Cwd     string            `json:"cwd,omitempty"`
	Env     map[string]string `json:"env"`
}

type layerBlockSpec struct {
	Flavor  string            `json:"flavor"`
	Label   string            `json:"label,omitempty"`
	Options layerBlockOptions `json:"options"`
}

type layerLayout struct {
	Block layerBlockSpec `json:"block"`
}

type newLayerPayload struct {
	SessionID string      `json:"session_id"`
	WindowID  string      `json:"window_id,omitempty"`
	Bounds    [4]float64  `json:"bounds"`
	Focus     bool        `json:"focus"`
	Layout    layerLayout `json:"layout"`
}

func (client *CLIClient) CreateLayer(req LayerRequest) (Layer, error) {
	if !validID(req.SessionID) {
		return Layer{}, fmt.Errorf("explicit session required")
	}
	if req.WindowID != "" && !validID(req.WindowID) {
		return Layer{}, fmt.Errorf("invalid Rex window ID")
	}
	env := launchEnv(req.Env)
	if err := validateLaunch(req.Label, req.Cwd, req.Command, env); err != nil {
		return Layer{}, err
	}
	payload, err := json.Marshal(newLayerPayload{
		SessionID: req.SessionID,
		WindowID:  req.WindowID,
		Bounds:    req.Bounds,
		Focus:     req.Focus,
		Layout: layerLayout{Block: layerBlockSpec{
			Flavor: "com.superlogical.terminal.shell",
			Label:  req.Label,
			Options: layerBlockOptions{
				Shell:   "none",
				Command: req.Command,
				Cwd:     req.Cwd,
				Env:     env,
			},
		}},
	})
	if err != nil {
		return Layer{}, err
	}
	raw, err := client.run("", "api", "call", "-s", req.SessionID, "session.new_layer", string(payload))
	if err != nil {
		return Layer{}, err
	}
	var result struct {
		Layer
		SessionID string `json:"session_id"`
		WindowID  string `json:"window_id"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return Layer{}, fmt.Errorf("invalid Rex layer result: %w", err)
	}
	if _, ok := identity(result.SessionID, req.SessionID); !ok {
		return Layer{}, fmt.Errorf("unexpected session in Rex layer result")
	}
	if result.WindowID != "" && (!validID(result.WindowID) || req.WindowID != "" && result.WindowID != req.WindowID) {
		return Layer{}, fmt.Errorf("unexpected window in Rex layer result")
	}
	if !validID(result.ID) || len(result.BlockIDs) == 0 {
		return Layer{}, fmt.Errorf("missing Rex layer or block ID")
	}
	seen := make(map[string]bool)
	for _, id := range result.BlockIDs {
		if !validID(id) || seen[id] {
			return Layer{}, fmt.Errorf("invalid or duplicate Rex layer block ID")
		}
		seen[id] = true
	}
	return result.Layer, nil
}

func (client *CLIClient) ListFloatingLayers(sessionID, windowID string) ([]FloatingLayer, error) {
	if !validID(sessionID) {
		return nil, fmt.Errorf("explicit session required")
	}
	if windowID != "" && !validID(windowID) {
		return nil, fmt.Errorf("invalid Rex window ID")
	}
	raw, err := client.run("", "api", "call", "-s", sessionID, "session.view")
	if err != nil {
		return nil, err
	}
	return floatingLayers(raw, sessionID, windowID)
}

// A partial view must not look like an empty window and cause creation of
// a second manager, or reuse a manager belonging to a different active tab.
func floatingLayers(raw []byte, sessionID, windowID string) ([]FloatingLayer, error) {
	var view struct {
		SessionID    string `json:"session_id"`
		ActiveWindow string `json:"active_window_id"`
		Windows      []struct {
			WindowID string `json:"window_id"`
			Layers   []struct {
				LayerID string `json:"layer_id"`
				Kind    string `json:"kind"`
				State   string `json:"state"`
				Blocks  []struct {
					BlockID string `json:"block_id"`
					Label   string `json:"label"`
				} `json:"blocks"`
			} `json:"layers"`
		} `json:"windows"`
	}
	if err := json.Unmarshal(raw, &view); err != nil {
		return nil, fmt.Errorf("invalid Rex session view: %w", err)
	}
	if view.SessionID != "" && view.SessionID != sessionID {
		return nil, fmt.Errorf("unexpected session in Rex view")
	}
	if view.Windows == nil || windowID == "" && len(view.Windows) > 1 && view.ActiveWindow == "" {
		return nil, fmt.Errorf("incomplete Rex window list")
	}
	layers := make([]FloatingLayer, 0)
	windows := make(map[string]bool)
	floatingIDs := make(map[string]bool)
	blocks := make(map[string]bool)
	for _, window := range view.Windows {
		if !validID(window.WindowID) || windows[window.WindowID] {
			return nil, fmt.Errorf("invalid or duplicate window in Rex view")
		}
		windows[window.WindowID] = true
		if windowID != "" && window.WindowID != windowID {
			continue
		}
		if window.Layers == nil {
			return nil, fmt.Errorf("missing layers in Rex view")
		}
		for _, layer := range window.Layers {
			if layer.Kind == "" {
				return nil, fmt.Errorf("missing layer kind in Rex view")
			}
			if layer.Kind != "floating" {
				continue
			}
			if !validID(layer.LayerID) || floatingIDs[layer.LayerID] || len(layer.Blocks) == 0 {
				return nil, fmt.Errorf("incomplete or duplicate floating layer in Rex view")
			}
			floatingIDs[layer.LayerID] = true
			floating := FloatingLayer{
				InactiveWindow: view.ActiveWindow != "" && window.WindowID != view.ActiveWindow,
				LayerID:        layer.LayerID,
				Minimized:      layer.State == "minimized",
				Blocks:         make([]Block, 0, len(layer.Blocks)),
			}
			for _, item := range layer.Blocks {
				if !validID(item.BlockID) || blocks[item.BlockID] {
					return nil, fmt.Errorf("invalid or duplicate floating block in Rex view")
				}
				blocks[item.BlockID] = true
				floating.Blocks = append(floating.Blocks, Block{
					ID:            item.BlockID,
					WindowID:      window.WindowID,
					SessionID:     sessionID,
					Label:         item.Label,
					ProgramStatus: StatusUnknown,
				})
			}
			layers = append(layers, floating)
		}
	}
	if view.ActiveWindow != "" && !windows[view.ActiveWindow] {
		return nil, fmt.Errorf("active window missing from Rex view")
	}
	return layers, nil
}

func (client *CLIClient) FocusBlock(sessionID, blockID string) error {
	if !validID(sessionID) || !validID(blockID) {
		return fmt.Errorf("explicit session and block required")
	}
	payload, err := json.Marshal(map[string]string{"session_id": sessionID, "block_id": blockID})
	if err != nil {
		return err
	}
	_, err = client.run("", "api", "call", "-s", sessionID, "session.focus_block", string(payload))
	return err
}

func (client *CLIClient) RaiseLayer(sessionID, layerID string) error {
	if !validID(sessionID) || !validID(layerID) {
		return fmt.Errorf("explicit session and layer required")
	}
	payload, err := json.Marshal(map[string]string{"session_id": sessionID, "layer_id": layerID})
	if err != nil {
		return err
	}
	_, err = client.run("", "api", "call", "-s", sessionID, "session.raise_layer", string(payload))
	return err
}

func (client *CLIClient) SetLayerState(sessionID, layerID, state string, focus bool) error {
	if !validID(sessionID) || !validID(layerID) {
		return fmt.Errorf("explicit session and layer required")
	}
	if state != "normal" && state != "minimized" {
		return fmt.Errorf("invalid layer state %q", state)
	}
	payload, err := json.Marshal(map[string]any{
		"session_id": sessionID,
		"layer_id":   layerID,
		"state":      state,
		"focus":      focus,
	})
	if err != nil {
		return err
	}
	_, err = client.run("", "api", "call", "-s", sessionID, "session.set_layer_state", string(payload))
	return err
}
