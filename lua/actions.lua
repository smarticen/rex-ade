local M = {}

function M.register(cfg)
  local function action(name, title, args)
    rex.action {
      name = name,
      title = title,
      run = function(ctx)
        local argv = { "rex", "run", "--keep-open", "--shell=none" }
        if ctx.session_id then
          table.insert(argv, "-s")
          table.insert(argv, ctx.session_id)
        end
        table.insert(argv, "--")
        table.insert(argv, cfg.bin)
        for _, arg in ipairs(args) do table.insert(argv, arg) end
        rex.exec.start(argv)
      end,
    }
  end
  action("ade_open", "ADE: Open Project", { "open" })
  action("ade_team", "ADE: Edit Team", { "team", "edit" })
  action("ade_status", "ADE: Status", { "status" })
  action("ade_board", "ADE: Team Workflow", { "board" })
  action("ade_tasks", "ADE: Tasks", { "tasks" })
  action("ade_resume", "ADE: Resume Task", { "resume" })
  local keys = cfg.keybindings or {}
  if keys.open_project then rex.bind(keys.open_project, "ade_open") end
  if keys.edit_team then rex.bind(keys.edit_team, "ade_team") end
  if keys.status then rex.bind(keys.status, "ade_status") end
  if keys.board then rex.bind(keys.board, "ade_board") end
  if keys.tasks then rex.bind(keys.tasks, "ade_tasks") end
  if keys.resume then rex.bind(keys.resume, "ade_resume") end
end

return M
