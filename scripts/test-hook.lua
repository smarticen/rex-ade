local calls = {}
rex = {
  args = { target = "block:1" },
  on = function(name, fn)
    assert(name == "terminal.program_status_changed")
    handler = fn
  end,
  exec = function(argv) table.insert(calls, table.concat(argv, " ")) end,
}
dofile("lua/status_hook.lua")
handler({}, { block_id = "block:2", record = { state = "idle" } })
handler({}, { block_id = "block:1", status = "idle" })
handler({ block_id = "block:1" }, { record = { state = "working" } })
handler({}, { block_id = "block:1", record = { state = "idle" } })
assert(#calls == 2)
assert(calls[1] == "rex-ade flush --block block:1 --event working")
assert(calls[2] == "rex-ade flush --block block:1 --event idle")
