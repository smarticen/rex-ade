package rex

import (
	"fmt"
	"sort"
	"strings"
)

// ResizeCall records a ResizePane invocation on MockClient.
type ResizeCall struct {
	SessionID     string
	Direction     string
	BeforeBlockID string
	AfterBlockID  string
	Ratio         float64
}

type mockLayerMeta struct {
	sessionID string
	windowID  string
}

// MockClient is an in-memory Rex client for unit tests.
type MockClient struct {
	Sessions      map[string]Session
	Windows       map[string]Window
	Blocks        map[string]Block
	Sent          map[string][]string
	Resizes       []ResizeCall
	Layers        map[string]FloatingLayer
	LayerRequests []LayerRequest
	BlockCwds     map[string]string
	Focused       string
	FocusedWindow string
	FocusedBlock  string
	RaisedLayer   string
	LayerStates   []LayerStateCall
	nextID        int
	layerMeta     map[string]mockLayerMeta
}

// LayerStateCall records a MockClient SetLayerState invocation.
type LayerStateCall struct {
	SessionID string
	LayerID   string
	State     string
	Focus     bool
}

func NewMockClient() *MockClient {
	return &MockClient{
		Sessions:  map[string]Session{},
		Windows:   map[string]Window{},
		Blocks:    map[string]Block{},
		Sent:      map[string][]string{},
		Layers:    map[string]FloatingLayer{},
		BlockCwds: map[string]string{},
		layerMeta: map[string]mockLayerMeta{},
	}
}

func (m *MockClient) genID(prefix string) string {
	m.nextID++
	return fmt.Sprintf("%s-%04d", prefix, m.nextID)
}

func (m *MockClient) ListSessions() ([]Session, error) {
	out := make([]Session, 0, len(m.Sessions))
	for _, s := range m.Sessions {
		out = append(out, s)
	}
	return out, nil
}

func (m *MockClient) CreateSession(label, _ string) (Session, error) {
	s := Session{ID: m.genID("ses"), Label: label}
	m.Sessions[s.ID] = s
	return s, nil
}

func (m *MockClient) FocusSession(sessionID string) error {
	m.Focused = sessionID
	return nil
}

func (m *MockClient) ListWindows(sessionID string) ([]Window, error) {
	var out []Window
	for _, w := range m.Windows {
		if sessionID == "" || w.SessionID == sessionID {
			out = append(out, w)
		}
	}
	return out, nil
}

func (m *MockClient) CreateWindow(sessionID, label, cwd string, _ []string, _ map[string]string) (Window, Block, error) {
	w := Window{ID: m.genID("win"), SessionID: sessionID, Label: label}
	b := Block{ID: m.genID("blk"), WindowID: w.ID, SessionID: sessionID, Label: "@lead", ProgramStatus: StatusIdle}
	m.Windows[w.ID] = w
	m.Blocks[b.ID] = b
	m.BlockCwds[b.ID] = cwd
	return w, b, nil
}

func (m *MockClient) FocusWindow(sessionID, windowID string) error {
	m.Focused = sessionID
	m.FocusedWindow = windowID
	return nil
}

func (m *MockClient) CloseWindow(windowID string) error {
	delete(m.Windows, windowID)
	for id, b := range m.Blocks {
		if b.WindowID == windowID {
			delete(m.Blocks, id)
			delete(m.BlockCwds, id)
		}
	}
	return nil
}

func (m *MockClient) ListBlocks(sessionID, windowID string) ([]Block, error) {
	var out []Block
	for _, b := range m.Blocks {
		if (sessionID == "" || b.SessionID == sessionID) && (windowID == "" || b.WindowID == windowID) {
			out = append(out, b)
		}
	}
	return out, nil
}

func (m *MockClient) GetBlock(blockID string) (Block, error) {
	b, ok := m.Blocks[blockID]
	if !ok {
		return Block{}, fmt.Errorf("block %q not found", blockID)
	}
	return b, nil
}

func (m *MockClient) SplitBlock(req SplitRequest) (Block, error) {
	b := Block{
		ID:            m.genID("blk"),
		WindowID:      req.WindowID,
		SessionID:     req.SessionID,
		Label:         req.Label,
		ProgramStatus: StatusWorking,
	}
	m.Blocks[b.ID] = b
	m.BlockCwds[b.ID] = req.Cwd
	return b, nil
}

func (m *MockClient) ResizePane(sessionID, direction, beforeBlockID, afterBlockID string, ratio float64) error {
	if sessionID == "" || beforeBlockID == "" || afterBlockID == "" || beforeBlockID == afterBlockID {
		return fmt.Errorf("invalid resize target")
	}
	if direction != "horizontal" && direction != "vertical" {
		return fmt.Errorf("invalid resize direction %q", direction)
	}
	if ratio <= 0 || ratio >= 1 {
		return fmt.Errorf("resize ratio must be between 0 and 1, got %v", ratio)
	}
	if _, ok := m.Blocks[beforeBlockID]; !ok {
		return fmt.Errorf("block %q not found", beforeBlockID)
	}
	if _, ok := m.Blocks[afterBlockID]; !ok {
		return fmt.Errorf("block %q not found", afterBlockID)
	}
	m.Resizes = append(m.Resizes, ResizeCall{
		SessionID:     sessionID,
		Direction:     direction,
		BeforeBlockID: beforeBlockID,
		AfterBlockID:  afterBlockID,
		Ratio:         ratio,
	})
	return nil
}

func (m *MockClient) CloseBlock(blockID string) error {
	b := m.Blocks[blockID]
	delete(m.Blocks, blockID)
	delete(m.BlockCwds, blockID)
	for _, other := range m.Blocks {
		if other.WindowID == b.WindowID {
			return nil
		}
	}
	delete(m.Windows, b.WindowID)
	return nil
}

func (m *MockClient) SetBlockLabel(blockID, label string) error {
	b, ok := m.Blocks[blockID]
	if !ok {
		return fmt.Errorf("block %q not found", blockID)
	}
	b.Label = label
	m.Blocks[blockID] = b
	return nil
}

func (m *MockClient) CreateLayer(req LayerRequest) (Layer, error) {
	if m.Layers == nil {
		m.Layers = map[string]FloatingLayer{}
	}
	if m.layerMeta == nil {
		m.layerMeta = map[string]mockLayerMeta{}
	}
	windowID := req.WindowID
	if windowID == "" {
		if w, ok := m.Windows[m.FocusedWindow]; ok && (req.SessionID == "" || w.SessionID == req.SessionID) {
			windowID = m.FocusedWindow
		} else {
			var ids []string
			for id, w := range m.Windows {
				if req.SessionID == "" || w.SessionID == req.SessionID {
					ids = append(ids, id)
				}
			}
			sort.Strings(ids)
			if len(ids) > 0 {
				windowID = ids[0]
			}
		}
	}
	block := Block{ID: m.genID("blk"), WindowID: windowID, SessionID: req.SessionID, Label: req.Label, ProgramStatus: StatusIdle}
	m.Blocks[block.ID] = block
	m.BlockCwds[block.ID] = req.Cwd
	layerID := m.genID("layer")
	m.Layers[layerID] = FloatingLayer{LayerID: layerID, Blocks: []Block{block}}
	m.layerMeta[layerID] = mockLayerMeta{sessionID: req.SessionID, windowID: windowID}
	m.LayerRequests = append(m.LayerRequests, req)
	return Layer{ID: layerID, BlockIDs: []string{block.ID}}, nil
}

func (m *MockClient) ListFloatingLayers(sessionID, windowID string) ([]FloatingLayer, error) {
	layers := make([]FloatingLayer, 0)
	for layerID, layer := range m.Layers {
		meta := m.layerMeta[layerID]
		if sessionID != "" && meta.sessionID != sessionID {
			continue
		}
		if windowID != "" && meta.windowID != windowID {
			continue
		}
		layers = append(layers, layer)
	}
	sort.Slice(layers, func(i, j int) bool { return layers[i].LayerID < layers[j].LayerID })
	return layers, nil
}

func (m *MockClient) FocusBlock(_, blockID string) error {
	m.FocusedBlock = blockID
	return nil
}

func (m *MockClient) RaiseLayer(_, layerID string) error {
	m.RaisedLayer = layerID
	return nil
}

func (m *MockClient) SetLayerState(sessionID, layerID, state string, focus bool) error {
	layer, ok := m.Layers[layerID]
	if !ok {
		return fmt.Errorf("layer %q not found", layerID)
	}
	if meta := m.layerMeta[layerID]; sessionID != "" && meta.sessionID != "" && meta.sessionID != sessionID {
		return fmt.Errorf("layer %q not found in session %q", layerID, sessionID)
	}
	layer.Minimized = state == "minimized"
	m.Layers[layerID] = layer
	m.LayerStates = append(m.LayerStates, LayerStateCall{SessionID: sessionID, LayerID: layerID, State: state, Focus: focus})
	if state == "normal" && focus {
		m.RaisedLayer = layerID
		if len(layer.Blocks) > 0 {
			m.FocusedBlock = layer.Blocks[0].ID
		}
	}
	return nil
}

func (m *MockClient) BlockCwd(blockID string) (string, error) {
	return m.BlockCwds[blockID], nil
}

func (m *MockClient) SendText(blockID, text string, _ bool) error {
	if _, ok := m.Blocks[blockID]; !ok {
		return fmt.Errorf("block %q not found", blockID)
	}
	m.Sent[blockID] = append(m.Sent[blockID], text)
	return nil
}

func (m *MockClient) CaptureBlock(blockID string) (string, error) {
	return strings.Join(m.Sent[blockID], "\n"), nil
}

var (
	_ Client = (*CLIClient)(nil)
	_ Client = (*MockClient)(nil)
)
