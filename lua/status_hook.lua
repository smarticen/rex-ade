local target = rex.args.target
local bin = rex.args.bin or "rex-ade"

rex.on("terminal.program_status_changed", function(ctx, ev)
  local block = ev.block_id or ctx.block_id
  if not block or (target and target ~= block) then return end
  local record = ev.record or {}
  local status = record.state or record.status
  if status == "working" or status == "blocked" or status == "idle" or status == "done" then
    rex.exec({ bin, "flush", "--block", block, "--event", status })
  end
end)
