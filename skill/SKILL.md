---
name: rex-ade
description: Coordinate multi-agent teammates and subagents inside Rex, including authoring local team.md on demand for single-repo or multi-repo workspaces.
---

# rex-ade Agent Skill

You are running inside a **rex-ade** managed Rex terminal session (`$REX_ADE_TEAM_FILE` is set).

## Tab conversation

The coordinator and members are peers. Start only missing roles with `rex-ade spawn @role`. Reuse their live panes across tasks. Use `rex-ade send @role "message"` for direct contact, `rex-ade say "update"` for the room, and `rex-ade chat` for context. Share progress, questions and results directly. Send updates proactively and finish each turn normally. The sender handles delivery. Do not start listeners or poll. Keep panes open after completion. Respect native approval prompts.

## 1. Check Workspace & Installed Harnesses
Before authoring or updating `$REX_ADE_TEAM_FILE`:
1. Check which agent CLIs are actually installed on this machine:
   ```bash
   rex-ade doctor --json
   ```
   Only use harnesses where `"Installed": true`.
2. Check `$REX_ADE_REPOS` (comma-separated relative repo paths). In a multi-repo workspace (e.g. `backend,frontend`), you may assign each member a specific `repo:` directory so they start directly in that repo (and isolate worktrees per repo when `worktree: isolated`).

## 2. Authoring or Updating `team.md` On Demand
`$REX_ADE_TEAM_FILE` does **not** need to exist beforehand. If the current task benefits from multi-agent collaboration, write `$REX_ADE_TEAM_FILE` directly using this exact YAML frontmatter + Markdown format:

```markdown
---
version: 1
layout:
  mode: sidebar
  max_panes: 3
  default_worktree: false
  board_ratio: 16
lead: architect
members:
  architect:
    harness: codex
    model: gpt-5.3-codex
    reasoning: high
    permission: full
    lifecycle: teammate
    role: Lead architect & coordinator
  backend_dev:
    harness: claude
    model: claude-sonnet-4-6
    reasoning: medium
    permission: full
    lifecycle: ephemeral
    worktree: isolated
    repo: backend
    role: Backend implementation & tests
  reviewer:
    harness: codex
    model: gpt-5.3-codex
    reasoning: xhigh
    permission: full
    lifecycle: ephemeral
    readonly: true
    role: Concurrency & edge-case reviewer
workflow:
  - "user -> architect: requirements & delivery"
  - "architect -> backend_dev: assign & scope"
  - "backend_dev <-> reviewer: discuss & review"
  - "reviewer -> architect: review verdict"
---

# Collaboration Protocol
- Describe task-specific分工, verification commands, and handoff rules here.
```

Field constraints:
- `layout.board`: optional bool (default `true`); controls whether `rex-ade start` opens the leftmost `workflow` pane.
- `layout.board_ratio`: optional int `10..45` (default `16`); width percentage of the leftmost `workflow` sidebar.
- `harness`: must be an installed harness from `rex-ade doctor --json` (`codex`, `claude`, `agy`, `dsh`, `opencode`, `pi`).
- `reasoning`: `low` | `medium` | `high` | `xhigh`.
- `permission`: `full` (default, no approval prompts) | `auto` | `readonly`.
- `lifecycle`: `teammate` (long-lived) | `ephemeral` (eligible after explicit completion and safe status).
- `worktree`: `inherit` | `isolated`.
- `repo`: optional relative subdirectory in multi-repo workspaces.
- `workflow`: optional list of collaboration edges rendered live in the leftmost `workflow` pane (`"from -> to: label"`, `"a <-> b: label"`, or structured `from`/`to`/`label`/`bidirectional`). Endpoints must be `user`, `all` (target only, directed only), or a defined member name; self-loops are rejected.

Always validate after writing or editing `$REX_ADE_TEAM_FILE` (this also records a rollback snapshot):
```bash
rex-ade team validate
```

For quick member updates without rewriting the whole file:
```bash
rex-ade team member set @reviewer --harness codex --model gpt-5.3-codex --reasoning xhigh --permission full
```

## 3. Spawning & Messaging Members (Zero Polling)
- In a manually started tab, check `rex-ade status` first. Use existing teammates in this tab. Do not start timers or duplicate roles.
- Spawn a member into the sidebar slot pool:
  ```bash
  rex-ade spawn @backend_dev
  rex-ade spawn @reviewer --reasoning xhigh
  ```
- Send one printable line (defaults to mid-turn **steer** while `working` on `codex`/`claude`/`pi`, automatically queues when target is `blocked` on an approval prompt; pass `--queue` to wait for idle/done or `--steer` to force; **never poll or sleep**):
  ```bash
  rex-ade send @backend_dev "Implement distributed lock in cancel.go and run go test ./..." --expect-reply
  ```
- Reply to an incoming `[rex-ade msg=<id> ...]` message:
  ```bash
  rex-ade reply <msg_id> "Done: added lock and 5 passing concurrency tests."
  ```

## 4. Assignment lifecycle

Use the returned alias. In a managed worker, run `rex-ade accept`, then `rex-ade progress "summary"` or `rex-ade blocked "reason"`. Send your result before running `rex-ade complete "result and checks"` or `rex-ade fail "reason"`. Inspect results with `rex-ade history`. Never resubmit uncertain input without checking the pane.

## 5. Task Management & Resume

Each task tab is persisted in `registry.json` with its layout and linked native agent session IDs. Users can list tasks with `rex-ade tasks`, inspect bound session IDs with `rex-ade task show <task>`, rename/archive/delete with `rex-ade task rename|archive|delete`, and reopen a closed tab with `rex-ade resume [task]` (automatically restoring the layout and resuming each agent's chat session where supported).
