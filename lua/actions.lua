local M = {}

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
  local rex_bin = resolve_executable("rex", dirs)

  -- rex.exec.start kills the child when the action returns unless detach is
  -- set, so every background command must be started detached.
  local function start(argv)
    local handle, err = rex.exec.start(argv, { detach = true, env = { PATH = env_path } })
    if not handle then
      error(err or "failed to start rex-ade")
    end
  end

  local function define(name, title, description, build)
    rex.action {
      name = name,
      title = title,
      description = description,
      category = "ADE",
      run = function(ctx)
        start(build(ctx or {}))
      end,
    }
  end

  local function new_tab(ctx, args)
    local argv = { rex_bin, "run", "--keep-open", "--shell=none" }
    add_flag(argv, "-s", ctx.session_id)
    add_flag(argv, "--env", "PATH=" .. env_path)
    argv[#argv + 1] = "--"
    return append_all(argv, args)
  end

  local function manager_args(ctx, extra)
    local argv = { ade_bin, "manage" }
    target_flags(argv, ctx)
    return append_all(argv, extra)
  end

  define("ade_manage", "ADE: Manage Projects & Tasks",
    "Open the floating project and task manager", function(ctx)
      return manager_args(ctx, {})
    end)
  define("ade_open", "ADE: Open Project",
    "Open or focus this project's Rex session", function(ctx)
      local argv = { ade_bin, "open" }
      return add_flag(argv, "--block", ctx.block_id)
    end)
  define("ade_team", "ADE: Edit Team",
    "Edit the effective team.md in a new tab", function(ctx)
      return new_tab(ctx, { ade_bin, "team", "edit" })
    end)
  define("ade_status", "ADE: Status",
    "Show teammate and program status in a new tab", function(ctx)
      return new_tab(ctx, { ade_bin, "status" })
    end)
  define("ade_board", "ADE: Team Workflow",
    "Show the shared team workflow board in a new tab", function(ctx)
      local argv = { ade_bin, "board" }
      target_flags(argv, ctx)
      return new_tab(ctx, argv)
    end)
  define("ade_tasks", "ADE: Tasks",
    "Manage projects and tasks in a floating pane", function(ctx)
      return manager_args(ctx, { "--tab", "tasks" })
    end)
  define("ade_resume", "ADE: Resume Task",
    "Resume a task from the floating manager", function(ctx)
      return manager_args(ctx, { "--tab", "tasks", "--scope", "closed" })
    end)

  local keys = cfg.keybindings or {}
  local function bind(key, action)
    if key then rex.bind(key, action) end
  end
  bind(keys.manage, "ade_manage")
  bind(keys.open_project, "ade_open")
  bind(keys.edit_team, "ade_team")
  bind(keys.status, "ade_status")
  bind(keys.board, "ade_board")
  bind(keys.tasks, "ade_tasks")
  bind(keys.resume, "ade_resume")
end

return M
