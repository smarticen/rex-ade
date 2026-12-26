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
  -- Default keybindings; set to false to keep Command Palette only, or override
  -- individual entries (set an entry to false to remove that shortcut).
  keybindings = {
    manage = "ctrl+a>a",
    switch = "ctrl+a>k",
    open_project = "ctrl+a>p",
    edit_team = "ctrl+a>e",
    status = "ctrl+a>s",
    board = "ctrl+a>w",
    tasks = "ctrl+a>l",
    resume = "ctrl+a>r",
  },
}

local function resolve_keybindings(override)
  if override == false then
    return {}
  end
  local merged = {}
  for key, value in pairs(defaults.keybindings) do
    merged[key] = value
  end
  if type(override) == "table" then
    for key, value in pairs(override) do
      merged[key] = value
    end
  end
  return merged
end

function M.setup(opts)
  local cfg = {}
  for key, value in pairs(defaults) do cfg[key] = value end
  opts = opts or {}
  for key, value in pairs(opts) do cfg[key] = value end
  cfg.keybindings = resolve_keybindings(opts.keybindings)
  actions.register(cfg)
  return M
end

return M
