package mailbox

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/smarticen/rex-ade/internal/state"
)

// Watch polls one head per active recipient in the foreground. A stale pane
// must not stop delivery to healthy teammates. Report only unresolved errors
// when the watch ends, including any ambiguous submissions made by this run.
func (m *Manager) Watch(ctx context.Context, interval time.Duration) error {
	if interval <= 0 {
		return fmt.Errorf("interval must be positive")
	}
	tick := time.NewTicker(interval)
	defer tick.Stop()
	failures := make(map[string]string)
	for ctx.Err() == nil {
		reg, err := state.Snapshot(m.Paths.StateDir)
		if err != nil {
			return err
		}
		var ids []string
		seen := make(map[string]bool)
		for _, msg := range reg.Messages {
			id := msg.ToBlock
			if seen[id] || msg.Status == "submitted" || msg.Status == "cancelled" {
				continue
			}
			seen[id] = true
			if agent := reg.Agents[id]; msg.Status == "queued" && agent != nil && !agent.Released {
				ids = append(ids, id)
			}
		}
		for id := range failures {
			if !seen[id] {
				delete(failures, id)
			}
		}
		sort.Strings(ids)
		for _, id := range ids {
			if ctx.Err() != nil {
				break
			}
			_, err := m.advance(ctx, id, "")
			if err == nil {
				delete(failures, id)
			} else if err != ctx.Err() {
				failures[id] = err.Error()
			}
		}
		select {
		case <-ctx.Done():
		case <-tick.C:
		}
	}
	if len(failures) == 0 {
		return nil
	}
	var reasons []string
	for _, reason := range failures {
		reasons = append(reasons, reason)
	}
	sort.Strings(reasons)
	return fmt.Errorf("%s", strings.Join(reasons, ", "))
}
