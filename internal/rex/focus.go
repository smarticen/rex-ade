package rex

import (
	"fmt"
	"os"
)

// FocusSession uses the app's session.select action, not a server API method.
// A tab change in the invoking pane's session needs no client permissions.
func (c *CLIClient) FocusSession(id string) error {
	if !validID(id) {
		return fmt.Errorf("explicit session required")
	}
	if block := os.Getenv("REX_BLOCK"); block != "" {
		if !validID(block) {
			return fmt.Errorf("invalid REX_BLOCK")
		}
		if current, err := c.InspectBlock(block); err == nil && current.SessionID == id {
			return nil
		}
	}
	target := os.Getenv("REX_CLIENT")
	if target != "" && !validID(target) {
		return fmt.Errorf("invalid REX_CLIENT")
	}
	if target == "" {
		var err error
		target, err = c.connectedApp()
		if err != nil {
			return err
		}
	}
	_, err := c.run("", "-C", target, "do", "session.select", "session_id="+id)
	return err
}

func (c *CLIClient) connectedApp() (string, error) {
	raw, err := c.run("", "client", "ls", "--json")
	if err != nil {
		return "", err
	}
	type connection struct {
		ID       string                `json:"id"`
		ClientID string                `json:"client_id"`
		State    string                `json:"connection_state"`
		Info     struct{ Kind string } `json:"info"`
	}
	clients, err := rows[connection](raw, "clients", nil)
	if err != nil {
		return "", err
	}
	var target string
	for _, client := range clients {
		if client.Info.Kind != "app" || client.State != "connected" {
			continue
		}
		id, ok := identity(client.ClientID, client.ID)
		if !ok {
			return "", fmt.Errorf("invalid Rex app client ID")
		}
		if target != "" {
			return "", fmt.Errorf("multiple Rex apps connected, select one with REX_CLIENT")
		}
		target = id
	}
	if target == "" {
		return "", fmt.Errorf("no Rex app connected")
	}
	return target, nil
}

// Inspect retrieves a pane identity without an unnecessary status request when
// the adapter can do so. Call GetBlock for authorization to send input.
func Inspect(c interface{ GetBlock(string) (Block, error) }, id string) (Block, error) {
	if reader, ok := c.(interface{ InspectBlock(string) (Block, error) }); ok {
		return reader.InspectBlock(id)
	}
	return c.GetBlock(id)
}
