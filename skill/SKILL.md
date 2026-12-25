---
name: rex-ade
description: Dynamically design and coordinate per-task multi-agent teams inside a blank Rex group chat tab by authoring $REX_ADE_TEAM_FILE on demand.
---

# rex-ade Agent Skill

You are running inside a **rex-ade** managed Rex terminal session (`$REX_ADE_TEAM_FILE` is set).

Every new task tab starts as a **blank group chat**: there is **no default team** and `$REX_ADE_TEAM_FILE` does not exist yet. Each tab has its own isolated `$REX_ADE_TEAM_FILE`, so designing a team here never leaks into other tabs or projects.

## When to Create a Team
- **Simple tasks**: Handle the request directly as `@lead` without creating `$REX_ADE_TEAM_FILE` or spawning teammates.
- **User-specified team**: When the user asks for specific roles, agent CLIs/models, repo ownership, or workflow edges, translate their specification directly into `$REX_ADE_TEAM_FILE`, validate it, and spawn the requested teammates.
- **Autonomous team design**: When a task is complex or naturally splits across distinct concerns (e.g., backend + frontend, implementation + independent review, investigation + fix + tests) and the user did not prescribe a team, design a minimal, focused team (typically 1–3 roles) tailored to the task, author `$REX_ADE_TEAM_FILE`, validate it, and coordinate the work.

## Tab Conversation Rules

The lead and spawned members are equal peers in this tab. Start only the roles you need with `rex-ade spawn @role`. Reuse their live panes across turns. Finish each turn normally; the sender handles delivery. Do not start listeners, timers, or poll. Keep panes open after completion. Respect native approval prompts.

### Messaging Discipline (Critical)
1. **Never send user-facing status to teammates:** `rex-ade send` and `rex-ade say` inject live prompts into teammate panes and trigger agent turns. Always report setup, spawn completion, readiness, and final answers directly to the user in your own reply—never via `rex-ade say` or `rex-ade send`.
2. **Standby spawn stays silent:** When the user only asks to create or prepare a teammate without giving them a task yet, write `team.md`, run `rex-ade team validate`, run `rex-ade spawn @role`, and reply to the user directly. Leave the new teammate idle—do NOT send welcome/ready/status broadcasts to its pane.
3. **Send only actionable work briefs via `rex-ade send @role`:** Include the concrete task goal, scope, constraints (e.g., read-only, do not edit project files), and expected deliverable/reply (`rex-ade reply <msg_id> "..."`). For harnesses without startup system-prompt flags (such as `agy`), include a concise role & constraint summary in the first task assignment.
4. **Restrict `rex-ade say`:** Use `rex-ade say` only when 2+ active teammates need a shared technical decision or interface update—never when only 1 teammate is present and never for meta-announcements.

## 1. Check Available Harnesses & Workspace
Before authoring or updating `$REX_ADE_TEAM_FILE`:
1. Check which agent CLIs are actually installed on this machine:
   ```bash
   rex-ade doctor --json
   ```
   Only reference harnesses where `"Installed": true`.
2. Check `$REX_ADE_REPOS` (comma-separated relative repo paths). In a multi-repo workspace (e.g., `backend,frontend`), you may assign a member a specific `repo:` directory so it starts directly in that repo (and isolates worktrees per repo when `worktree: isolated`).

## 2. Author or Update Per-Task `team.md`
Write `$REX_ADE_TEAM_FILE` directly using YAML frontmatter + a Markdown collaboration protocol body. Match `lead:` to `$REX_ADE_ROLE` (usually `lead` on a blank tab):

```markdown
---
version: 1
layout:
  mode: sidebar
  max_panes: 3
  default_worktree: false
  board_ratio: 16
lead: lead
members:
  lead:
    harness: codex
    model: default
    reasoning: high
    permission: full
    lifecycle: teammate
    role: Task lead & coordinator
  api_dev:
    harness: claude
    model: default
    reasoning: medium
    permission: full
    lifecycle: teammate
    repo: backend
    role: Implement API changes and unit tests
  reviewer:
    harness: codex
    model: default
    reasoning: xhigh
    permission: full
    lifecycle: teammate
    readonly: true
    role: Review concurrency, edge cases, and diffs
workflow:
  - "user -> lead: requirements & delivery"
  - "lead -> api_dev: assign & scope"
  - "api_dev <-> reviewer: discuss & review"
  - "reviewer -> lead: review verdict"
---

# Collaboration Protocol
- Describe task-specific ownership, file boundaries, verification commands, and handoff rules here.
```

Field constraints:
- `layout.board`: optional bool (default `true`); controls whether the leftmost `workflow` pane is shown when launched with `--team`.
- `layout.board_ratio`: optional int `10..45` (default `16`); width percentage of the leftmost `workflow` sidebar.
- `layout.max_panes`: optional int `1..12` (default `3`); max concurrent non-lead worker panes.
- `harness`: must be an installed harness from `rex-ade doctor --json` (`codex`, `claude`, `agy`, `dsh`, `opencode`, `pi`).
- `model`: model ID supported by the user's local harness, or `default` to let the CLI use its own configured default model.
- `reasoning`: `low` | `medium` | `high` | `xhigh`.
- `permission`: `full` (default, no approval prompts) | `auto` | `readonly`. **Important:** for read-only collaborating roles (e.g., `researcher`, `reviewer`, `auditor`), always set `permission: full` together with `readonly: true` instead of `permission: readonly`. `permission: readonly` turns on CLI sandbox/plan restrictions (`agy --mode plan`, `codex --sandbox read-only`, `claude --permission-mode plan`) that can block teammates from running `rex-ade send`/`reply`/`chat` against `~/.config/rex-ade` and `~/.local/state/rex-ade`.
- `lifecycle`: `teammate` (long-lived in this tab) | `ephemeral` (eligible for slot recycling after explicit completion).
- `worktree`: `inherit` | `isolated`.
- `readonly`: `true` adds a review-only instruction ("do not modify project files") to the spawned member's prompt without breaking `rex-ade` collaboration commands.
- `repo`: optional relative subdirectory in multi-repo workspaces.
- `workflow`: optional list of collaboration edges rendered live in the leftmost `workflow` pane (`"from -> to: label"`, `"a <-> b: label"`, or structured `from`/`to`/`label`/`bidirectional`). Endpoints must be `user`, `all` (target only, directed only), or a defined member name; self-loops are rejected.

### Validate (Required Before Spawning)
Always validate after writing or editing `$REX_ADE_TEAM_FILE` (this checks schema + installed harnesses and records a rollback snapshot):
```bash
rex-ade team validate
```
The leftmost `workflow` sidebar watches `$REX_ADE_TEAM_FILE` and refreshes automatically.

### Incremental Updates
To add, update, or remove a single member without rewriting the whole file (bootstrapping a minimal lead-only file if `$REX_ADE_TEAM_FILE` does not exist yet):
```bash
rex-ade team member set @reviewer --harness codex --model default --reasoning xhigh --permission full --readonly --role "Edge-case review"
rex-ade team member rm @reviewer
```
To inspect or roll back revisions:
```bash
rex-ade team history
rex-ade team undo
```

## 3. Spawn & Message Members (Zero Polling)
- Check `rex-ade status` first to see who is already active in this tab. Reuse live teammates and do not duplicate roles.
- Spawn only the roles you need into the sidebar slot pool:
  ```bash
  rex-ade spawn @api_dev
  rex-ade spawn @reviewer --reasoning xhigh
  ```
- Send one printable line with a clear, actionable task brief (never user-facing status or spawn announcements). Defaults to mid-turn **steer** while `working` on `codex`/`claude`/`pi`, automatically queues when target is `blocked` on an approval prompt; pass `--queue` to wait for idle/done or `--steer` to force; **never poll or sleep**:
  ```bash
  rex-ade send @api_dev "Implement distributed lock in cancel.go and run go test ./..." --expect-reply
  ```
- Broadcast a shared technical update (only when 2+ active teammates need it—never for announcing that a teammate was created/ready):
  ```bash
  rex-ade say "API schema frozen; starting integration checks."
  ```
- Reply to an incoming `[rex-ade msg=<id> ...]` message:
  ```bash
  rex-ade reply <msg_id> "Done: added lock and 5 passing concurrency tests."
  ```

## 4. Assignment Lifecycle
Use the returned alias. In a managed worker, run `rex-ade accept`, then `rex-ade progress "summary"` or `rex-ade blocked "reason"`. Send your result before running `rex-ade complete "result and checks"` or `rex-ade fail "reason"`. Inspect results with `rex-ade history`. Never resubmit uncertain input without checking the pane.

## 5. Task Management & Resume
Each task tab is persisted in `registry.json` with its isolated `team_file`, layout snapshot, and linked native agent session IDs. Users can list tasks with `rex-ade tasks`, inspect bound sessions and `team_file` with `rex-ade task show <task>`, rename/archive/delete with `rex-ade task rename|archive|delete`, and reopen a closed tab with `rex-ade resume [task]` (automatically restoring the layout and resuming each agent's chat session where supported).
