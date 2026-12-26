local M = {}
local switcher = require("plugins.rex-ade.lua.switcher")

local function is_executable(path)
  local file = io.open(path, "rb")
  if not file then
    return false
  end
  local ok = file:read(1) ~= nil
  file:close()
  return ok
end

-- Rex runs registered actions in the server process, whose PATH can be minimal
-- (e.g. /usr/bin:/bin on macOS). Build a usable PATH and resolve executables
-- explicitly so shortcuts work regardless of how the server was launched.
local function path_dirs()
  local dirs, seen = {}, {}
  local function add(dir)
    if dir and dir ~= "" and not seen[dir] then
      seen[dir] = true
      table.insert(dirs, dir)
    end
  end
  for dir in (os.getenv("PATH") or ""):gmatch("[^:]+") do
    add(dir)
  end
  local home = os.getenv("HOME")
  if home and home ~= "" then
    add(home .. "/.local/bin")
    add(home .. "/bin")
    add(home .. "/go/bin")
    add(home .. "/Library/Application Support/com.superlogical.rex/RexServer/Versions/Current/Rex Server.app/Contents/MacOS")
    add(home .. "/Library/Application Support/com.superlogical.rex/RexServer/Rex Server.app/Contents/MacOS")
  end
  local gobin = os.getenv("GOBIN")
  if gobin and gobin ~= "" then
    add(gobin)
  end
  for dir in (os.getenv("GOPATH") or ""):gmatch("[^:]+") do
    add(dir .. "/bin")
  end
  add("/Applications/Rex.app/Contents/MacOS")
  add("/opt/homebrew/bin")
  add("/usr/local/bin")
  return dirs
end

local function resolve_executable(name, dirs)
  if not name or name == "" or name:find("/", 1, true) then
    return name
  end
  for _, dir in ipairs(dirs) do
    local candidate = dir .. "/" .. name
    if is_executable(candidate) then
      return candidate
    end
  end
  return name
end

local function add_flag(argv, flag, value)
  if value ~= nil and value ~= "" then
    argv[#argv + 1] = flag
    argv[#argv + 1] = value
  end
  return argv
end

local function append_all(argv, extra)
  for _, value in ipairs(extra or {}) do
    argv[#argv + 1] = value
  end
  return argv
end

local function target_flags(argv, ctx)
  add_flag(argv, "--session", ctx.session_id)
  return add_flag(argv, "--block", ctx.block_id)
end

function M.register(cfg)
  local dirs = path_dirs()
  local env_path = table.concat(dirs, ":")
  local ade_bin = resolve_executable(cfg.bin, dirs)
  local rex_override = os.getenv("REX_BIN")
  local rex_bin = resolve_executable(rex_override and rex_override ~= "" and rex_override or "rex", dirs)

  -- rex.exec.start kills the child when the action returns unless detach is
  -- set, so every background command must be started detached.
  local function action_env(ctx)
    return { PATH = env_path, REX_BLOCK = ctx.block_id, REX_CLIENT = ctx.client_id }
  end

  local function start(argv, ctx)
    -- A detached ADE command has no implicit terminal. A new Rex terminal,
    -- however, must receive its own REX_BLOCK from Rex.
    local env = argv[1] == ade_bin and action_env(ctx) or { PATH = env_path }
    local handle, err = rex.exec.start(argv, { detach = true, env = env })
    if not handle then
      error(err or "failed to start rex-ade")
    end
  end

  local function define(name, title, keywords, run)
    rex.action {
      name = name,
      title = "ADE · " .. title,
      keywords = keywords,
      category = "ADE",
      run = function(ctx) return run(ctx or {}) end,
    }
  end

  local function new_tab(ctx, args, keep)
    local argv = { rex_bin, "run", "--shell=none" }
    if keep then argv[#argv + 1] = "--keep-open" end
    add_flag(argv, "-s", ctx.session_id)
    add_flag(argv, "--env", "PATH=" .. env_path)
    argv[#argv + 1] = "--"
    start(append_all(argv, args), ctx)
  end

  local function manager(ctx, extra)
    local argv = target_flags({ ade_bin, "manage" }, ctx)
    start(append_all(argv, extra), ctx)
  end

  local function native(ctx, mode, fallback)
    local argv = target_flags({ ade_bin, "_palette" }, ctx)
    return switcher(rex.ui, ctx, argv, action_env(ctx), fallback or function() manager(ctx) end, mode)
  end

  define("ade_manage", "Projects & Tasks…", "manage projects tasks new rename", function(ctx)
    return native(ctx, "workspace")
  end)
  define("ade_switch", "Quick Switch…", "focus member task project rename", function(ctx)
    return native(ctx)
  end)
  define("ade_tasks", "Open Task Explorer", "manager tree tabs tasks projects", function(ctx)
    manager(ctx, { "--tab", "tasks" })
  end)
  define("ade_resume", "Resume Task…", "manager closed restore", function(ctx)
    return native(ctx, "resume", function()
      manager(ctx, { "--tab", "tasks", "--scope", "closed" })
    end)
  end)
  define("ade_open", "Open Current Project", "focus session", function(ctx)
    start(add_flag({ ade_bin, "open" }, "--block", ctx.block_id), ctx)
  end)
  define("ade_board", "Workflow", "team board members", function(ctx)
    new_tab(ctx, target_flags({ ade_bin, "board" }, ctx))
  end)
  define("ade_team", "Edit Team", "team.md members", function(ctx)
    new_tab(ctx, target_flags({ ade_bin, "team", "edit" }, ctx))
  end)
  define("ade_status", "Team Status…", "team members programs focus", function(ctx)
    return native(ctx, "status", function()
      new_tab(ctx, target_flags({ ade_bin, "status", "--details" }, ctx), true)
    end)
  end)

  local keys = cfg.keybindings or {}
  local function bind(key, action)
    if key then rex.bind(key, action) end
  end
  bind(keys.manage, "ade_manage")
  bind(keys.switch, "ade_switch")
  bind(keys.open_project, "ade_open")
  bind(keys.edit_team, "ade_team")
  bind(keys.status, "ade_status")
  bind(keys.board, "ade_board")
  bind(keys.tasks, "ade_tasks")
  bind(keys.resume, "ade_resume")
end

return M
