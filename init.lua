-- rex-ade: Explicit, zero-daemon Agentic Development Environment plugin for Rex.
-- Install via rexpkg or copy to ~/.config/rex/plugins/rex-ade/ and load from ~/.config/rex/init.lua:
--   require("plugins.rex-ade").setup({})
--
-- Non-intrusive by design:
--   * Never hijacks ordinary Rex tabs, panes, or keybindings.
--   * Only acts when explicitly invoked via Command Palette / keybinding / CLI.

local M = {}

local actions = require("plugins.rex-ade.lua.actions")

local defaults = {
  bin = "rex-ade",
  -- Optional keybindings; set to false to keep Command Palette only.
  keybindings = {
    open_project = nil, -- e.g. "ctrl+a>p"
    new_task = nil,     -- e.g. "ctrl+a>t"
    edit_team = nil,    -- e.g. "ctrl+a>e"
    status = nil,       -- e.g. "ctrl+a>s"
    board = nil,        -- e.g. "ctrl+a>w"
    tasks = nil,        -- e.g. "ctrl+a>l"
    resume = nil,       -- e.g. "ctrl+a>r"
  },
}

function M.setup(opts)
  local cfg = {}
  for key, value in pairs(defaults) do cfg[key] = value end
  for key, value in pairs(opts or {}) do cfg[key] = value end
  actions.register(cfg)
  return M
end

return M
