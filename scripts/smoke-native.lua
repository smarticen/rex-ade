-- Only appended to the isolated smoke server's configuration. Use the real
-- switcher, Rex Lua runtime, exec transport and Go commands. Supply the
-- answers at the same boundary where a connected GUI would take over.
do
  local switch = require("plugins.rex-ade.lua.switcher")
  local function scenario(name, mode, answers, text)
    rex.action{
      name = name,
      title = name,
      run = function(ctx)
        local index, entered, previous = 0, false, nil
        local ui = {}
        function ui.pick(prompt)
          index = index + 1
          assert(prompt.title ~= "" and prompt.placeholder == "Search")
          local expected = assert(answers[index], "unexpected prompt")
          for _, item in ipairs(prompt.items) do
            local response = expected(item, previous)
            if response == "cancel" then return nil, "cancelled" end
            if response then
              previous = item
              return item.id
            end
          end
          error("missing choice " .. index .. " in " .. name)
        end
        function ui.input(prompt)
          assert(text and not entered and index == #answers)
          entered = true
          if name == "smoke_create" then
            assert(prompt.confirm == "Create" and prompt.value == "")
          else
            assert(prompt.confirm == "Rename" and prompt.value == "smoke")
          end
          return text
        end
        local argv = {"rex-ade", "_palette", "--session", ctx.session_id, "--block", ctx.block_id}
        switch(ui, ctx, argv, {REX_BLOCK = ctx.block_id}, function()
          error("unexpected fallback in " .. name)
        end, mode)
        assert(index == #answers and entered == (text ~= nil))
      end,
    }
  end

  scenario("smoke_rename", "workspace", {
    function(i) return i.id == "task:smoke" and i.detail == "Current" end,
    function(i) return i.id == "edit:smoke" and i.title == "Rename Task…" end,
  }, "工作区 α")

  scenario("smoke_status", "status", {
    function(i) return i.title == "@coder" and i.id:match("^pane:") end,
  })

  -- Check the final two prompt payloads together. Cancelling at Resume
  -- must leave the original tab closed and its saved chats untouched.
  scenario("smoke_cancel_resume", "workspace", {
    function(i)
      return i.id == "task:smoke" and i.title:match("^%s+工作区 α$") and not i.subtitle and i.detail ~= nil
    end,
    function(i, previous)
      if i.id == "resume:smoke" then
        assert(i.title == "Resume Task" and i.subtitle == "workspace" and i.detail == previous.detail)
        return "cancel"
      end
    end,
  })

  scenario("smoke_create", "workspace", {
    function(i) return i.title == "workspace" and i.id:match("^project:") end,
    function(i) return i.title == "New Task…" and i.id:match("^new:") end,
  }, "Native task")
end
