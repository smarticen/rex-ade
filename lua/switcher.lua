-- Native prompts only run inside an explicit Rex action. Closing a prompt
-- (or letting it time out) ends that action without running a command.
local function unavailable(reason)
  return reason == "unsupported" or reason == "no_client"
    or reason == "busy" or reason == "failed"
end

local function needs_name(id)
  return id:match("^rename:") or id:match("^edit:") or id:match("^new:")
end

local function load_view(argv, env)
  local response = rex.exec(argv, { env = env, timeout = 8 })
  if not response or not response.ok then return end
  local ok, view = pcall(rex.json.decode, response.stdout)
  if ok and type(view) == "table" and type(view.items) == "table" then
    return view
  end
end

-- Never wrap a yielding UI call in pcall. Validate first and accept only
-- one of the IDs shown in this particular prompt.
local function choose(ui, view)
  if not view then return nil, "failed" end
  local items, offered = {}, {}
  for _, item in ipairs(view.items) do
    if type(item) ~= "table" or type(item.id) ~= "string" or item.id == "" or offered[item.id]
        or type(item.title) ~= "string" or not item.title:find("%S") then
      return nil, "failed"
    end
    if ui.input or not needs_name(item.id) then
      items[#items + 1] = item
      offered[item.id] = item
    end
  end
  if #items == 0 or #items > 2000 then return nil, "failed" end
  if #items == 1 and (offered.manage or offered.status) then return nil, "direct" end
  local title = view.title
  if type(title) ~= "string" or title == "" then title = "Quick Switch" end
  local id, reason = ui.pick {
    title = title,
    placeholder = "Search",
    items = items,
  }
  if not id then return nil, reason end
  if type(id) == "string" and offered[id] then return id, nil, offered[id] end
end

return function(ui, ctx, argv, env, fallback, mode)
  if not ctx.block_id or ctx.block_id == "" or not (ui and ui.pick and rex.json and rex.json.decode) then
    return fallback()
  end
  if mode then
    argv[#argv + 1] = "--view"
    argv[#argv + 1] = mode
  end
  local view = load_view(argv, env)
  local id, reason, row = choose(ui, view)
  if mode == "workspace" and id and (id:match("^task:") or id:match("^project:") or id:match("^here:")) then
    argv[#argv + 1] = "--menu"
    argv[#argv + 1] = id
    view = load_view(argv, env)
    -- Keep the exact date and distinguishing suffix of a history row
    -- visible while confirming Resume. Never use that label as a target.
    local first = view and view.items[1]
    if row.icon == "clock" and type(first) == "table" and first.id == "resume:" .. id:sub(6) then
      first.detail = row.detail
    end
    id, reason = choose(ui, view)
  end
  if not id then
    if reason == "direct" or unavailable(reason) then return fallback() end
    return
  end
  argv[#argv + 1] = "--select"
  argv[#argv + 1] = id
  if needs_name(id) then
    local create = id:match("^new:")
    local previous = (create or view.automatic) and "" or view.current or ""
    local name, why = ui.input {
      title = create and ("New Task · " .. view.title) or "Task Name",
      value = previous,
      confirm = create and "Create" or "Rename",
    }
    if not name and unavailable(why) then return fallback() end
    if type(name) ~= "string" or not name:find("%S") or name == previous then return end
    argv[#argv + 1] = "--name"
    argv[#argv + 1] = name
  end

  -- Rex for Mac restores the original text view while dismissing a native
  -- prompt. A focus change in that transition can leave keys going to the
  -- previous terminal. Yield inside this action only, before revalidating
  -- the target. No background timer, event listener or retry.
  if not id:match("^edit:") and not id:match("^rename:") then
    rex.exec({"/bin/sleep", "0.18"}, { timeout = 1 })
  end
  if id == "manage" or id == "status" then return fallback() end

  -- A failed operation may already have opened a tab. Do not retry it.
  local result, err = rex.exec(argv, { env = env, timeout = 120 })
  if not result or not result.ok then
    local message = result and result.stderr
    error(message and message ~= "" and message or err or "Unable to switch")
  end
end
