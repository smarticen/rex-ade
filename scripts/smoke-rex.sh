#!/usr/bin/env bash
# Optional integration check. It owns one isolated Rex server, a temporary
# HOME and an echo harness. No user session or installed agent is used.
set -euo pipefail
cd "$(dirname "$0")/.."
real_rex="${REX_BIN:-$(command -v rex || true)}"
if [[ -z "$real_rex" || ! -x "$real_rex" ]]; then
  echo 'Set REX_BIN to a Rex CLI executable.' >&2
  exit 1
fi
command -v jq >/dev/null
export ADE_SMOKE_REX="$real_rex"
lab="$(mktemp -d /tmp/rex-ade-smoke.XXXXXXXX)"
server_pid=""
cleanup() {
  local code=$?
  if [[ -n "$server_pid" ]]; then
    kill -TERM "$server_pid" 2>/dev/null || true
    wait "$server_pid" || true
  fi
  if [[ "$code" -ne 0 && -f "$lab/server.log" ]]; then
    tail -20 "$lab/server.log" >&2
  fi
  rm -rf -- "$lab"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

mkdir -p "$lab"/{bin,home,workspace,state,config,server,ade}
if [[ -n "${ADE_SMOKE_BIN:-}" ]]; then
  [[ -x "$ADE_SMOKE_BIN" && "$ADE_SMOKE_BIN" == /* ]] || { echo "ADE_SMOKE_BIN must be an executable absolute path" >&2; exit 1; }
  ln -s "$ADE_SMOKE_BIN" "$lab/bin/rex-ade"
else
  go build -o "$lab/bin/rex-ade" ./cmd/rex-ade
fi
unset REX_BLOCK REX_CLIENT REX_SESSION REX_WINDOW REX_SERVER CODEX_THREAD_ID CODEX_SESSION_ID NO_COLOR
unset REX_ADE_TASK REX_ADE_ROOT REX_ADE_PROJECT REX_ADE_ROLE REX_ADE_TEAM_FILE REX_ADE_TASK_TEAM_FILE
export HOME="$lab/home" SHELL=/bin/sh PATH="$lab/bin:$PATH" TERM=xterm-256color
export XDG_CONFIG_HOME="$HOME/.config" XDG_STATE_HOME="$HOME/.local/state" XDG_DATA_HOME="$HOME/.local/share" XDG_CACHE_HOME="$HOME/.cache"
export CODEX_HOME="$HOME/.codex" REX_ADE_CONFIG_DIR="$lab/ade" REX_ADE_STATE_DIR="$lab/state"
export REX_BIN="$lab/bin/rex" ADE_SMOKE_ENDPOINT="unix://$lab/rex.sock"

cat > "$REX_BIN" <<'EOF'
#!/bin/sh
exec "$ADE_SMOKE_REX" --autostart=false -S "$ADE_SMOKE_ENDPOINT" "$@"
EOF
cat > "$lab/bin/codex" <<'EOF'
#!/bin/sh
if [ "$1" = exec ]; then echo 'Smoke report'; exit 0; fi
status() { printf '\033]7501;state=%s:app=codex\033\\' "$1"; }
status idle
while IFS= read -r line; do
  case "$line" in
    blocked|working|idle|done) status "$line" ;;
    *) status working; printf 'Received %s\n' "$line"; status done ;;
  esac
done
EOF
chmod 700 "$REX_BIN" "$lab/bin/codex"
printf '[harnesses.codex]\nbin = "%s/bin/codex"\n' "$lab" > "$lab/ade/harnesses.toml"
cat > "$lab/team.md" <<'EOF'
---
version: 1
layout:
  mode: sidebar
  max_panes: 4
lead: lead
members:
  lead:
    harness: codex
    role: Lead
  coder:
    harness: codex
    role: Implementation
  reviewer:
    harness: codex
    role: Review
    permission: readonly
    readonly: true
workflow:
  - "user -> lead: requirements"
  - "lead -> coder: implement"
  - "lead -> reviewer: review"
---
EOF
smoke_ui="$PWD/scripts/smoke-native.lua"
cd "$lab/workspace"
rex-ade setup --rex-config-dir "$lab/config" >/dev/null
# Only this private server has the scripted answers used by the native UI tests.
printf '\n' >>"$lab/config/init.lua"
cat "$smoke_ui" >>"$lab/config/init.lua"
rex-ade doctor --json | jq -e --arg bin "$lab/bin/codex" '.[] | select(.Harness.Name=="codex") | .Harness.Bin==$bin' >/dev/null
cp "$lab/team.md" "$lab/original.md"
rex-ade team validate --file "$lab/team.md" >/dev/null
cmp "$lab/team.md" "$lab/original.md"

"$real_rex" server run --listen "$ADE_SMOKE_ENDPOINT" --state-dir "$lab/server" \
  --restore=false --config "$lab/config/init.lua" --no-fs --log-level warn >"$lab/server.log" 2>&1 &
server_pid=$!

eventually() {
  local n
  for ((n=0;n<50;n++)); do
    if "$@" 2>"$lab/poll.err"; then return 0; fi
    sleep 0.1
  done
  printf 'Timed out waiting for %s\n' "$*" >&2
  cat "$lab/poll.err" >&2
  return 1
}
server_ready() { rex whoami --json | jq -e --arg ep "$ADE_SMOKE_ENDPOINT" '.endpoint==$ep' >/dev/null; }
eventually server_ready
rex session new isolated --cwd "$PWD" --json --shell=none -- /bin/cat >"$lab/session"
sid="$(jq -r .session_id "$lab/session")"
window="$(jq -r '.initial_windows[0].window_id' "$lab/session")"
shell="$(jq -r '.initial_windows[0].block_ids[0]' "$lab/session")"
blocks() { rex block ls -s "$sid" --json; }
pane() { blocks | jq -er --arg n "$1" '[.blocks[]|select(.label==$n)|.block_id] | if length==1 then .[0] else empty end'; }
visible() { rex capture -b "$1" --trim | grep -F -- "$2" >/dev/null; }
gone() { blocks | jq -e --arg id "$1" 'all(.blocks[]; .block_id != $id)' >/dev/null; }
focused() { rex session inspect "$sid" --json | jq -e --arg id "$1" 'any(.windows[];.focused_block_id==$id)' >/dev/null; }
status_is() { rex block call -b "$1" program_status | jq -e --arg status "$2" '.records[0].state==$status' >/dev/null; }

# An unregistered directory is available immediately. Merely opening either
# prompt cannot create a project record or launch a tab.
here="$(rex-ade _palette --session "$sid" --block "$shell" --view workspace |
  jq -er '.items[0] | select(.detail=="Current folder" and (.id|startswith("here:"))) | .id')"
rex-ade _palette --block "$shell" --view workspace --menu "$here" |
  jq -e '.items|length==2 and .[1].title=="New Task…"' >/dev/null
[[ ! -s "$lab/ade/projects.json" ]]
REX_BLOCK="$shell" rex-ade start --keep-shell --team "$lab/team.md" --name smoke @coder @reviewer >/dev/null
lead="$(pane @lead)"
coder="$(pane @coder)"
board="$(pane workflow)"
eventually status_is "$coder" idle
eventually visible "$board" '@coder'
rex block call -b "$board" resize '{"columns":20,"rows":12}' >/dev/null
eventually visible "$board" 'Explore'
rex send-key -b "$board" j enter
eventually focused "$coder"
reviewer="$(pane @reviewer)"
row="$(rex capture -b "$board" --trim | awk '/@reviewer/ && !r {r=NR} END {print r}')"
[[ -n "$row" ]]
printf '\033[<0;4;%sM\033[<0;4;%sm' "$row" "$row" | rex send -b "$board"
eventually focused "$reviewer"
rex-ade board --once --json --block "$lead" | jq -e --arg reviewer "$reviewer" '
  .active_count==3 and .total_count==3 and .task_slug=="smoke"
  and any(.members[]; .block_id==$reviewer and .readonly and .review_only and .permission=="readonly")
' >/dev/null
echo 'Start, workflow, permissions and member focus passed'

send() { REX_BLOCK="$lead" rex-ade send @coder "$@" --queue --wait 0; }
send first | grep -F 'status=submitted' >/dev/null
eventually status_is "$coder" "done"
send second | grep -F 'status=submitted' >/dev/null
rex send -b "$coder" $'blocked\r'
eventually status_is "$coder" blocked
send delayed | grep -F 'status=queued' >/dev/null
rex-ade inbox | grep -F delayed >/dev/null
rex send -b "$coder" $'idle\r'
# An idle notification on its own must never inject queued input.
eventually status_is "$coder" idle
rex-ade inbox | jq -e '.Body=="delayed" and .Status=="queued"' >/dev/null
rex-ade watch 1.5s --interval 100ms
[[ -z "$(rex-ade inbox)" ]]
eventually visible "$coder" delayed
eventually status_is "$coder" "done"
rex send -b "$reviewer" $'blocked\r'
eventually status_is "$reviewer" blocked
REX_BLOCK="$lead" rex-ade say 'Shared decision' --queue --wait 0 >"$lab/delivery"
grep -Eq '^@coder msg=[^ ]+ status=submitted$' "$lab/delivery"
grep -Eq '^@reviewer msg=[^ ]+ status=queued$' "$lab/delivery"
msg="$(rex-ade inbox | jq -er --arg who "$reviewer" 'select(.ToBlock==$who and .Body=="Shared decision") | .ID')"
rex-ade resolve "$msg" cancelled
[[ -z "$(rex-ade inbox)" ]]
[[ "$(REX_BLOCK="$lead" rex-ade chat | grep -Fc 'Shared decision')" == 1 ]]
echo 'Fast replies, blocked queue, foreground watch and partial broadcast passed'

# Read the exact native views. Display metadata never includes message bodies.
palette() { rex-ade _palette --session "$sid" --block "$lead" "$@"; }
palette --view workspace | jq -e '
  .title=="Projects & Tasks" and .items[0].icon=="folder" and .items[0].detail=="1 task"
  and .items[1].id=="task:smoke" and .items[1].detail=="Current" and .items[-1].id=="manage"
' >/dev/null
palette --view workspace --menu task:smoke | jq -e --arg who "$coder" '
  any(.items[]; .id=="pane:"+$who) and any(.items[]; .id=="reveal:task:smoke")
  and all(.items[]; .id!="resume:smoke")
' >/dev/null
palette --view status | jq -e --arg who "$reviewer" '
  any(.items[];.id=="pane:"+$who and .detail=="Blocked") and .items[-1].id=="status"
  and (tostring | contains("Shared decision") | not)
' >/dev/null

# With no GUI attached the native picker must fall back to a floating layer.
rex "do" -s "$sid" -b "$lead" ade_switch --timeout 8s >/dev/null
eventually pane "ADE · Task Explorer" >"$lab/manager"
manager="$(cat "$lab/manager")"
rex block call -b "$manager" resize '{"columns":34,"rows":10}' >/dev/null
eventually visible "$manager" smoke
# A project and its task share one tree. Click the actual disclosure, then
# drive child selection, details, action dismissal and filtering by keyboard.
eventually visible "$manager" '▾ workspace'
row="$(rex capture -b "$manager" | awk '/▾ workspace/ && !r {r=NR} END {print r}')"
[[ -n "$row" ]]
printf '\033[<0;4;%sM\033[<0;4;%sm' "$row" "$row" | rex send -b "$manager"
eventually visible "$manager" '▸ workspace'
rex send-key -b "$manager" n
eventually visible "$manager" 'New Task   workspace'
rex send -b "$manager" '导航'
eventually visible "$manager" '↵ Create'
rex send-key -b "$manager" esc
eventually visible "$manager" '▸ workspace'
rex-ade tasks --json | jq -e 'length==1' >/dev/null
rex send-key -b "$manager" right
eventually visible "$manager" '↵ Focus'
rex send-key -b "$manager" right
eventually visible "$manager" '← Back'
rex send-key -b "$manager" left
rex send -b "$manager" '?'
eventually visible "$manager" 'Collapse All'
rex send-key -b "$manager" esc
eventually visible "$manager" '↵ Focus'
rex send -b "$manager" 's'
eventually visible "$manager" 'Filter'
rex send-key -b "$manager" esc
eventually visible "$manager" '↵ Focus'
rex send-key -b "$manager" /
rex send -b "$manager" 'smoke'
eventually visible "$manager" '▾ workspace'
eventually visible "$manager" '↵ Apply'
rex send-key -b "$manager" esc
eventually visible "$manager" '↵ Focus'
rex "do" -s "$sid" -b "$lead" ade_resume >/dev/null
eventually visible "$manager" 'No closed tasks'
palette --view workspace --menu task:smoke --select reveal:task:smoke
eventually visible "$manager" '↵ Focus'
rex "do" -s "$sid" -b "$lead" ade_manage --timeout 8s >/dev/null
rex "do" -s "$sid" -b "$lead" ade_tasks --timeout 8s >/dev/null
eventually visible "$manager" '↵ Focus'
[[ "$(pane "ADE · Task Explorer")" == "$manager" ]]
rex send-key -b "$manager" q
eventually gone "$manager"
rex "do" -s "$sid" -b "$lead" smoke_rename --timeout 12s >/dev/null
eventually visible "$board" '工作区'
rex "do" -s "$sid" -b "$lead" smoke_status --timeout 12s >/dev/null
eventually focused "$coder"
echo 'Rex plugin, fallback, reuse and rename passed'

rex window new -s "$sid" keeper --cwd "$PWD" --shell=none --json -- /bin/cat >"$lab/keeper"
keeper="$(jq -r '.block_ids[0]' "$lab/keeper")"
rex block close "$(pane @reviewer)"
rex-ade tasks --json | jq -e '.[0].panes[2].closed' >/dev/null
rex window close "$window"
rex-ade tasks --json | jq -e '.[0].status=="closed"' >/dev/null
rex "do" -s "$sid" -b "$keeper" smoke_cancel_resume --timeout 12s >/dev/null
rex-ade tasks --json | jq -e '.[0] | .status=="closed" and (.resume_count // 0)==0' >/dev/null
echo 'Native history, action context and cancellation passed'
REX_BLOCK="$keeper" rex-ade resume smoke --new-tab --fresh >/dev/null
lead="$(pane @lead)"
rex-ade tasks --json | jq -e '.[0] | .name=="工作区 α" and .resume_count==1 and .panes[2].closed' >/dev/null
REX_BLOCK="$lead" rex-ade chat | grep -F delayed >/dev/null
REX_BLOCK="$lead" rex-ade spawn @reviewer >/dev/null
rex-ade tasks --json | jq -e '.[0].panes | length==3 and all(.[]; .closed != true)' >/dev/null
REX_BLOCK="$lead" rex-ade delegate @reviewer 'Run a test' | grep -F 'Smoke report' >/dev/null
if rex-ade task close smoke 2>/dev/null; then echo 'Closed a manual tab' >&2; exit 1; fi
eventually pane @lead >/dev/null
echo 'Close, restore, chat history, respawn and delegation passed'

# A stale explicit target must not create an unrelated project session.
if rex-ade task new missing --session missing --dir "$PWD" >/dev/null 2>&1; then exit 1; fi
rex session ls --json | jq -e --arg session "$sid" '(.sessions // .) | length==1 and .[0].session_id==$session' >/dev/null
# A project-owned tab can be closed only when all its panes are managed.
rex-ade task new sample --dir "$PWD" >"$lab/create.out" 2>"$lab/create.err" || {
  cat "$lab/create.err" >&2
  exit 1
}
rex-ade task show sample --json | jq -e '.status=="active" and (.manual != true)' >/dev/null
sample="$(rex-ade task show sample --json)"
owner="$(jq -er '.panes[0].block_id' <<<"$sample")"
owner_session="$(jq -er '.session_id' <<<"$sample")"
rex "do" -s "$owner_session" -b "$owner" smoke_create --timeout 16s >/dev/null
rex-ade task show "Native task" --json | jq -e --argjson sample "$sample" '
  .status=="active" and .session_id==$sample.session_id and .window_id!=$sample.window_id
' >/dev/null
rex-ade task close "Native task" >/dev/null
rex-ade task delete "Native task" >/dev/null
rex-ade task close sample >/dev/null
rex-ade task archive sample >/dev/null
rex-ade task show sample --json | jq -e '.status=="archived"' >/dev/null
rex-ade task delete sample >/dev/null
for name in 搜索功能 回归测试; do
  rex-ade task new "$name" --dir "$PWD" >"$lab/create.out" 2>"$lab/create.err" || {
    cat "$lab/create.err" >&2
    exit 1
  }
done
if rex-ade task new 回归测试 --dir "$PWD" >/dev/null 2>&1; then
  echo 'Created a duplicate active task' >&2
  exit 1
fi
rex-ade tasks --json | jq -e '[.[] | select(.name=="搜索功能" or .name=="回归测试")] |
  length==2 and (map(.id) | unique | length)==2 and (map(.window_id) | unique | length)==2' >/dev/null
for name in 搜索功能 回归测试; do
  rex-ade task close "$name" >/dev/null
  rex-ade task delete "$name" >/dev/null
done
rex-ade tasks --json | jq -e 'length==1 and .[0].id=="smoke"' >/dev/null
echo 'Project session, Unicode task names and task lifecycle passed'

# Launch from an actual Rex terminal so the default launcher-close path also
# sees SIGHUP. The original tab still contains the same two role aliases.
rex window new -s "$sid" second --cwd "$PWD" --shell=none --json -- \
  "$lab/bin/rex-ade" start --name second --no-board --team "$lab/team.md" @coder >"$lab/second"
second_window="$(jq -r '.window_id' "$lab/second")"
second_shell="$(jq -r '.block_ids[0]' "$lab/second")"
second_ready() {
  rex-ade task show second --json > "$lab/second-task" &&
    jq -e --arg win "$second_window" '.window_id==$win and .status=="active" and (.panes|length)==2' "$lab/second-task" >/dev/null
}
eventually second_ready
eventually gone "$second_shell"
second_lead="$(jq -r '.panes[0].block_id' "$lab/second-task")"
second_coder="$(jq -r '.panes[1].block_id' "$lab/second-task")"
eventually status_is "$second_coder" idle
REX_BLOCK="$second_lead" rex-ade send @coder 'Only for the second tab' --wait 0 | grep -F 'status=submitted' >/dev/null
eventually status_is "$second_coder" "done"
# The terminal may wrap anywhere within a received wire message.
rex capture -b "$second_coder" | tr -d '\r\n' | grep -F 'Only for the second tab' >/dev/null
REX_BLOCK="$lead" rex-ade chat >"$lab/original-chat"
REX_BLOCK="$second_lead" rex-ade chat >"$lab/second-chat"
grep -Fq 'Only for the second tab' "$lab/original-chat" && exit 1
grep -Fq delayed "$lab/second-chat" && exit 1
grep -Fq 'Only for the second tab' "$lab/second-chat"
REX_BLOCK="$second_lead" rex-ade status --json | jq -e --arg win "$second_window" 'length==2 and all(.[]; .Window==$win)' >/dev/null
REX_BLOCK="$second_lead" rex-ade status --all --json | jq -e 'map(.Window) | unique | length >= 2' >/dev/null
REX_BLOCK="$second_coder" rex-ade complete "Second tab result"
REX_BLOCK="$second_lead" rex-ade history | jq -e 'length==1 and .[0].Result=="Second tab result"' >/dev/null
REX_BLOCK="$lead" rex-ade history | jq -e 'all(.[]; .Result!="Second tab result")' >/dev/null
REX_BLOCK="$lead" rex-ade history --all | jq -e 'any(.[]; .Result=="Second tab result")' >/dev/null
rex send -b "$second_coder" $'blocked\r'
eventually status_is "$second_coder" blocked
REX_BLOCK="$second_lead" rex-ade send @coder 'Second queue' --wait 0 | grep -F 'status=queued' >/dev/null
[[ -z "$(REX_BLOCK="$lead" rex-ade inbox)" ]]
queued="$(REX_BLOCK="$second_lead" rex-ade inbox | jq -er 'select(.Body=="Second queue") | .ID')"
REX_BLOCK="$lead" rex-ade inbox --all | jq -e --arg id "$queued" '.ID==$id' >/dev/null
rex-ade resolve "$queued" cancelled
rex window close "$second_window"
echo 'In-pane launcher exit, same-alias delivery, status, results and inbox isolation passed'
