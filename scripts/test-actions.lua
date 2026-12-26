-- Only explicit actions and bindings are available to the plugin in this test.
-- A global listener, background process at load time or implicit send must fail.
local actions, keys, started = {}, {}, {}
rex = {
  action = function(def) actions[def.name] = def end,
  bind = function(key, name) keys[key] = name end,
  exec = {
    start = function(argv, opts)
      assert(opts.detach and opts.env.PATH)
      if argv[1] == "/tmp/ade cli" then
        assert(opts.env.REX_BLOCK == "block:one" and opts.env.REX_CLIENT == "client:1")
      else
        assert(not opts.env.REX_BLOCK and not opts.env.REX_CLIENT)
      end
      started[#started + 1] = argv
      return {}
    end,
  },
}
package.preload["plugins.rex-ade.lua.switcher"] = assert(loadfile("lua/switcher.lua"))
package.preload["plugins.rex-ade.lua.actions"] = assert(loadfile("lua/actions.lua"))
local plugin = dofile("init.lua")
plugin.setup({ bin = "/tmp/ade cli", keybindings = { manage = "ctrl+b>a", tasks = false } })
assert(#started == 0)
assert(keys["ctrl+b>a"] == "ade_manage")
assert(keys["ctrl+a>a"] == nil and keys["ctrl+a>l"] == nil)
for _, name in pairs(keys) do assert(actions[name]) end
for _, action in pairs(actions) do
  assert(action.category == "ADE" and action.title:find("^ADE · "))
  assert(type(action.keywords) == "string" and not action.repeats)
end
assert(actions.ade_manage.title == "ADE · Projects & Tasks…")
assert(actions.ade_board.title == "ADE · Workflow")

local function run(name)
  local prev = #started
  actions[name].run({session_id = "session:demo", block_id = "block:one", client_id = "client:1"})
  assert(#started == prev + 1)
  local argv = started[#started]
  local command = table.concat(argv, " ")
  assert(command:find("/tmp/ade cli", 1, true))
  assert(command:find("--block block:one", 1, true))
  return command
end

assert(run("ade_manage"):find("manage --session session:demo", 1, true))
assert(run("ade_tasks"):find("--tab tasks", 1, true))
assert(run("ade_resume"):find("--scope closed", 1, true))
assert(run("ade_open"):find("open --block", 1, true))
assert(run("ade_board"):find("board --session session:demo", 1, true))
assert(run("ade_status"):find("status", 1, true))
assert(run("ade_team"):find("team edit", 1, true))

assert(keys["ctrl+a>k"] == "ade_switch")
assert(run("ade_switch"):find("manage", 1, true))
assert(not run("ade_board"):find("--keep-open", 1, true))
assert(run("ade_status"):find("--keep-open", 1, true))

local picked, reason, typed, applied, calls, fail, load_error
local handoffs = 0
local function handoff(argv,opts)
  if argv[1] ~= "/bin/sleep" then return false end
  assert(not opts.detach and opts.timeout==1 and tonumber(argv[2]) < 0.25)
  handoffs=handoffs+1
  return true
end
local ctx = {session_id = "session:demo", block_id = "block:one", client_id = "client:1"}
local function select_item(id, why, name)
  picked, reason, typed, applied, calls = id, why, name, nil, 0
  local count = #started
  actions.ade_switch.run(ctx)
  return #started - count
end

local fixture = {current = "current", items = {
  {id = "pane:block:here", title = "@lead", detail = "Focus", icon = "star"},
  {id = "rename:one", title = "Rename Task…", icon = "tag"},
  {id = "project:abc", title = "app", detail = "Open", icon = "folder"},
  {id = "focus:active", title = "  API", subtitle = "app", detail = "Focus", icon = "terminal"},
  {id = "resume:closed", title = "  UI", subtitle = "app", detail = "Resume", icon = "clock"},
  {id = "manage", title = "Open Task Explorer", icon = "branch"},
}}
local view = fixture
rex.json = {decode = function(s)
  assert(s == "fixture")
  if load_error == "decode" then error("unexpected JSON") end
  return view
end}
rex.ui = {
  pick = function(opts)
    assert(opts.title == "Quick Switch")
    assert(opts.placeholder == "Search" and not opts.multiple and not opts.allow_other)
    assert(opts.items[1].id == "pane:block:here" and opts.items[1].icon == "star")
    assert(opts.items[#opts.items].id == "manage" and not opts.items[#opts.items].subtitle)
    local parent = rex.ui.input and 3 or 2
    assert(opts.items[parent].id == "project:abc")
    assert(opts.items[parent + 1].id == "focus:active" and opts.items[parent + 1].title == "  API")
    assert(opts.items[parent + 2].id == "resume:closed" and opts.items[parent + 2].subtitle == "app")
    if rex.ui.input then
      assert(#opts.items == 6 and opts.items[2].id == "rename:one")
    else
      assert(#opts.items == 5)
    end
    return picked, reason
  end,
  input = function(opts)
    assert(opts.title == "Task Name" and opts.confirm == "Rename")
    assert(opts.value == (fixture.automatic and "" or "current"))
    return typed, reason
  end,
}
setmetatable(rex.exec, {__call = function(_, argv, opts)
  if handoff(argv, opts) then return {ok=true} end
  assert(argv[1] == "/tmp/ade cli" and argv[2] == "_palette")
  assert(argv[4] == "session:demo" and argv[6] == "block:one")
  assert(opts.env.REX_BLOCK == ctx.block_id and opts.env.REX_CLIENT == ctx.client_id)
  calls = calls + 1
  if calls == 1 then
    assert(#argv == 6)
    if load_error == "cli" then return {ok = false} end
    return {ok = true, stdout = "fixture"}
  end
  assert(calls == 2)
  applied = argv
  if fail then return {ok = false, stderr = "stale selection"} end
  return {ok = true}
end})

for _, why in ipairs({"timeout", "cancelled"}) do
  assert(select_item(nil, why) == 0 and not applied)
  assert(select_item("rename:one", why) == 0 and not applied)
end
for _, why in ipairs({"unsupported", "no_client", "busy", "failed"}) do
  assert(select_item(nil, why) == 1 and not applied)
  assert(select_item("rename:one", why) == 1 and not applied)
end
assert(handoffs == 0)
assert(select_item("manage") == 1 and not applied and handoffs == 1)
assert(select_item("rename:one", nil, "   ") == 0 and not applied)
assert(select_item("rename:one", nil, "current") == 0 and not applied)
assert(select_item("focus:unknown") == 0 and not applied)
for _, bad in ipairs({"cli", "decode"}) do
  load_error = bad
  assert(select_item("focus:active") == 1 and not applied)
end
load_error = nil
for _, bad in ipairs({
  {}, {items = {}}, {items = {{}}}, {items = {{id = "blank", title = " "}}},
  {items = {{id = "dup", title = "one"}, {id = "dup", title = "two"}}},
}) do
  view = bad
  assert(select_item("focus:active") == 1 and not applied)
end
view = fixture
local input = rex.ui.input
rex.ui.input = nil
assert(select_item("focus:active") == 0 and applied[8] == "focus:active")
assert(select_item("rename:one") == 0 and not applied)
rex.ui.input = input
fixture.current = nil
assert(select_item("manage") == 1 and not applied)
fixture.current, fixture.automatic = "app · Apr 9  ·  14:05", true
assert(select_item("rename:one", nil, "") == 0 and not applied)
assert(select_item("rename:one", nil, "New name") == 0 and applied[10] == "New name")
fixture.current, fixture.automatic = "current", nil
local name = [[-变量 $HOME "quoted" 'abc']]
assert(select_item("rename:one", nil, name) == 0 and #applied == 10)
assert(applied[9] == "--name" and applied[10] == name)
for _, id in ipairs({"pane:block:here", "focus:active", "resume:closed", "project:abc"}) do
  assert(select_item(id) == 0 and #applied == 8)
  assert(applied[7] == "--select" and applied[8] == id)
end
fail = true
local success, err = pcall(select_item, "focus:active")
assert(not success and err:find("stale selection", 1, true) and calls == 2)

-- The primary entry opens one project tree. Only the selected row gets
-- an action prompt. Each response is restricted to its own offered IDs.
local views = {
  workspace = {title="Projects & Tasks", items={
    {id="here:source", title="Web", icon="folder"},
    {id="project:web", title="Web", icon="folder"},
    {id="task:auth", title="  Authentication", detail="Dec 25 14:00 · 4c12", icon="clock"},
    {id="manage", title="Open Task Explorer", icon="branch"},
  }},
  ["here:source"] = {title="Web", items={
    {id="here:source", title="Open Project", icon="folder"},
    {id="new:source", title="New Task…", icon="plus"},
  }},
  ["project:web"] = {title="Web", items={
    {id="project:web", title="Open Project", icon="folder"},
    {id="new:web", title="New Task…", icon="plus"},
  }},
  ["task:auth"] = {title="Web · Authentication", current="Authentication", items={
    {id="resume:auth", title="Resume Task", icon="clock"},
    {id="edit:auth", title="Rename Task…", icon="tag"},
    {id="reveal:task:auth", title="Show in Task Explorer", icon="branch"},
  }},
  resume = {title="Resume Task",items={{id="resume:auth",title="Authentication",icon="clock"}}},
  status = {title="Team Status",items={{id="pane:b",title="@dev",icon="person"},{id="status",title="Open Full Status",icon="document"}}},
}
local flow, chosen, typed_name
rex.json.decode = function(s) return assert(views[s]) end
setmetatable(rex.exec, {__call=function(_, argv, opts)
  if handoff(argv, opts) then return {ok=true} end
  assert(argv[2]=="_palette" and argv[7]=="--view" and opts.env.REX_BLOCK==ctx.block_id)
  if #argv==8 then return {ok=true, stdout=argv[8]} end
  if #argv==10 and argv[9]=="--menu" then
    assert(argv[8]=="workspace")
    return {ok=true,stdout=argv[10]}
  end
  assert(not chosen)
  chosen=argv
  return {ok=true}
end})
rex.ui.pick=function(opts)
  assert(opts.title and opts.placeholder=="Search")
  if opts.title == "Web · Authentication" then
    assert(opts.items[1].detail == "Dec 25 14:00 · 4c12")
  end
  local answer=table.remove(flow,1)
  return answer,answer==false and "cancelled" or nil
end
rex.ui.input=function(opts)
  if opts.confirm=="Create" then
    assert(opts.title=="New Task · Web" and opts.value=="")
  else
    assert(opts.confirm=="Rename" and opts.value=="Authentication")
  end
  return typed_name,"cancelled"
end
local function native(action, responses, text)
  local before=#started
  flow,chosen,typed_name=responses,nil,text
  actions[action].run(ctx)
  return #started-before
end
assert(native("ade_manage",{false})==0 and not chosen)
assert(native("ade_manage",{"here:source","new:source"})==0 and not chosen)
assert(native("ade_manage",{"here:source","new:source"},name)==0 and chosen[12]=="new:source" and chosen[14]==name)
assert(native("ade_manage",{"here:source","here:source"})==0 and chosen[12]=="here:source")
assert(native("ade_manage",{"task:auth",false})==0 and not chosen)
assert(native("ade_manage",{"task:auth","new:web"},"x")==0 and not chosen)
assert(native("ade_manage",{"project:web","new:web"})==0 and not chosen)
assert(native("ade_manage",{"project:web","new:web"}," ")==0 and not chosen)
assert(native("ade_manage",{"project:web","new:web"},name)==0 and chosen[12]=="new:web" and chosen[14]==name)
local prior=handoffs
assert(native("ade_manage",{"task:auth","edit:auth"},"改名")==0 and chosen[10]=="task:auth" and chosen[14]=="改名")
assert(handoffs==prior)
assert(native("ade_manage",{"task:auth","reveal:task:auth"})==0 and chosen[12]=="reveal:task:auth")
assert(handoffs==prior+1)
assert(native("ade_manage",{"manage"})==1 and not chosen and handoffs==prior+2)
assert(native("ade_resume",{"resume:auth"})==0 and chosen[10]=="resume:auth")
assert(native("ade_status",{"pane:b"})==0 and chosen[10]=="pane:b")
assert(native("ade_status",{"status"})==1 and not chosen)
assert(table.concat(started[#started]," "):find("status --details --session",1,true))

keys = {}
plugin.setup({keybindings = false})
assert(next(keys) == nil)
print("Rex actions OK")
