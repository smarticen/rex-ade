package mailbox

import (
	"encoding/json"
	"fmt"
	"github.com/smarticen/rex-ade/internal/rex"
	"github.com/smarticen/rex-ade/internal/state"
	"os"
	"os/exec"
)

const deliveryScript = `
local deadline = os.time() + 90
repeat
  local result = rex.exec({rex.args.bin, "_drain", rex.args.target})
  if not result or not result.ok or result.stdout ~= "pending\n" then return end
  local remaining = deadline - os.time()
  if remaining <= 0 then return end
  local event = rex.wait("terminal.program_status_changed", {block_id=rex.args.target}, remaining)
  if not event then return end
until false
`

func (manager *Manager) schedule(target *state.Agent) error {
	if _, ok := manager.Client.(*rex.CLIClient); !ok {
		return nil
	}
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	args, err := json.Marshal(map[string]string{"bin": binary, "target": target.Block})
	if err != nil {
		return err
	}
	command := exec.Command("rex", "do", "-s", target.Session, "-e", deliveryScript, "--args", string(args))
	if output, err := command.CombinedOutput(); err != nil {
		return fmt.Errorf("queued, Rex delivery: %w (%s)", err, output)
	}
	return nil
}

func (manager *Manager) Drain(id string) (bool, error) {
	registry, err := state.Open(manager.Paths.StateDir)
	if err != nil {
		return false, err
	}
	defer registry.Close()
	target := registry.Agents[id]
	pending := registry.Pending(id)
	if target == nil || target.Released || pending == nil || pending.Status != "queued" {
		return false, nil
	}
	block, err := manager.Client.GetBlock(id)
	if err != nil || !target.Matches(block) {
		return false, err
	}
	if block.ProgramStatus == rex.StatusBlocked {
		if target.Awaiting {
			target.Awaiting = false
			err = registry.Save()
		}
		return true, err
	}
	if block.ProgramStatus == rex.StatusWorking {
		if target.Awaiting {
			target.Awaiting = false
			if err = registry.Save(); err != nil {
				return true, err
			}
		}
		if !manager.canSteer(target, *pending) {
			return true, nil
		}
	}
	if _, _, err = manager.dispatch(registry, target); err != nil {
		return false, err
	}
	return registry.Pending(id) != nil, nil
}
