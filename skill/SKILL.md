---
name: rex-ade
description: Design, reuse, and coordinate project-level (default) and session-level (explicit override) multi-agent teams inside a Rex tab.
---

# rex-ade Agent Skill

You are running inside a **rex-ade** managed Rex terminal session.

## Layered Team Scope (Project Default + Session Override)

`rex-ade` organizes `team.md` into two layers (both stored outside the Git repository under `~/.config/rex-ade/teams/`):

1. **Project-level `team.md`** (`$REX_ADE_PROJECT_TEAM_FILE`, `<TeamsDir>/<projectKey>.md`) — **default**. Shared and automatically reused by every new task tab opened in this project.
2. **Session/task-level `team.md`** (`$REX_ADE_TASK_TEAM_FILE`, `<TeamsDir>/<projectKey>--<taskID>.md`) — **optional per-tab override**.

### Resolution & Editing Priority (Always Follow)
- **Reading / spawning / workflow board**: if the session-level `team.md` exists, it takes precedence; otherwise the project-level `team.md` is used.
- **Modifying `team.md`**: if the session-level `team.md` already exists for this tab, edit the session-level file; otherwise edit the project-level file.
- **When neither file exists**: default to creating and editing the **project-level** `team.md` (`$REX_ADE_PROJECT_TEAM_FILE`) so future tasks in this project can reuse the team directly.
- **Only create a session-level `team.md` when the user explicitly asks** for a separate team just for the current task/session (write `$REX_ADE_TASK_TEAM_FILE` or pass `--scope session` to `rex-ade team ...`).

### Environment Variables
- `$REX_ADE_TEAM_FILE`: effective `team.md` path at pane startup (session-level if present, otherwise project-level default).
- `$REX_ADE_PROJECT_TEAM_FILE`: project-level `team.md` path.
- `$REX_ADE_TASK_TEAM_FILE`: session/task-level `team.md` override path for this tab.
- `$REX_ADE_TEAM_SCOPE`: active scope at startup (`project` or `session`).
- `$REX_ADE_REPOS`: comma-separated relative repo paths in this workspace.
- `$REX_ADE_ROLE`: your role name (without `@`).

> Note: If a session-level `team.md` is created mid-session after startup, `rex-ade spawn`, `rex-ade team ...`, and `rex-ade board` dynamically switch to the session-level file automatically—run `rex-ade team path` whenever you want to confirm the currently active target path.

## When to Create or Update a Team
- **Existing project team**: When a project-level `team.md` already exists, `rex-ade start` loads it automatically. Reuse its defined roles directly with `rex-ade spawn @role`, or update it when the user asks to change the team.
- **Simple tasks (no team yet)**: Handle the request directly as `@lead` without creating a `team.md` or spawning teammates.
- **User-specified team**: Translate the user's requested roles, agent CLIs/models, repo ownership, or workflow edges into `team.md`, validate it, and spawn the requested teammates. Target the **project-level** file by default; target the **session-level** file (`--scope session` / `$REX_ADE_TASK_TEAM_FILE`) only if the user explicitly asks for a team scoped solely to this task/session (or if a session-level file already exists for this tab).
- **Autonomous team design**: When a task is complex or naturally splits across distinct concerns (e.g., backend + frontend, implementation + independent review, investigation + fix + tests) and no team exists yet, design a minimal, focused team (typically 1–3 roles), author the project-level `team.md` (unless the user asked for a session-only team), validate it, and coordinate the work.

## Tab Conversation Rules

The lead and spawned members are equal peers in this tab. Start only the roles you need with `rex-ade spawn @role`. Reuse their live panes across turns. Finish each turn normally; the sender handles delivery. Do not start listeners, timers, or poll. Keep panes open after completion. Respect native approval prompts.

### Messaging Discipline (Critical)
1. **Never send user-facing status to teammates:** `rex-ade send` and `rex-ade say` inject live prompts into teammate panes and trigger agent turns. Always report setup, spawn completion, readiness, and final answers directly to the user in your own reply—never via `rex-ade say` or `rex-ade send`.
2. **Standby spawn stays silent:** When the user only asks to create or prepare a teammate without giving them a task yet, write `team.md`, run `rex-ade team validate`, run `rex-ade spawn @role`, and reply to the user directly. Leave the new teammate idle—do NOT send welcome/ready/status broadcasts to its pane.
3. **Send only actionable work briefs via `rex-ade send @role`:** Include the concrete task goal, scope, constraints (e.g., read-only, do not edit project files), and expected deliverable/reply (`rex-ade reply <msg_id> "..."`). For harnesses without startup system-prompt flags (such as `agy`), include a concise role & constraint summary in the first task assignment.
4. **Restrict `rex-ade say`:** Use `rex-ade say` only when 2+ active teammates need a shared technical decision or interface update—never when only 1 teammate is present and never for meta-announcements.

## 1. Check Available Harnesses & Workspace
Before authoring or updating `team.md`:
1. Check which agent CLIs are actually installed on this machine:
   ```bash
   rex-ade doctor --json
   ```
   Only reference harnesses where `"Installed": true`.
2. Check which `team.md` is active (`session` if it exists, else `project`):
   ```bash
   rex-ade team path
   rex-ade team path --scope project
   rex-ade team path --scope session
   ```
3. Check `$REX_ADE_REPOS` (comma-separated relative repo paths). In a multi-repo workspace (e.g., `backend,frontend`), you may assign a member a specific `repo:` directory so it starts directly in that repo (and isolates worktrees per repo when `worktree: isolated`).

## 2. Author or Update `team.md`
Write to the active target file (`$(rex-ade team path)` — `$REX_ADE_TASK_TEAM_FILE` if a session override exists or was explicitly requested; otherwise `$REX_ADE_PROJECT_TEAM_FILE`) using YAML frontmatter + a Markdown collaboration protocol body. Match `lead:` to `$REX_ADE_ROLE` (usually `lead` on a blank tab):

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
- Describe ownership, file boundaries, verification commands, and handoff rules here.
```

Field constraints:
- `layout.board`: optional bool (default `true`); controls whether the leftmost `workflow` pane is shown when launched with an existing `team.md`.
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
Always validate after writing or editing `team.md` (this checks schema + installed harnesses and records a rollback snapshot):
```bash
rex-ade team validate                  # validates session override if present, else project team
rex-ade team validate --scope project  # validate project-level team.md explicitly
rex-ade team validate --scope session  # validate session-level team.md explicitly
```
The leftmost `workflow` sidebar watches both project-level and session-level `team.md` files and refreshes automatically.

### Incremental Updates
To add, update, or remove a single member without rewriting the whole file (follows session > project priority; when neither exists, bootstraps a minimal lead-only **project-level** file by default, or **session-level** with `--scope session`):
```bash
rex-ade team member set @reviewer --harness codex --model default --reasoning xhigh --permission full --readonly --role "Edge-case review"
rex-ade team member set @qa --harness claude --model default --scope session --role "Session-only QA"
rex-ade team member rm @reviewer
```
To inspect or roll back revisions (also accepts `--scope project|session` or `--file <path>`):
```bash
rex-ade team history
rex-ade team undo
```

## 3. Spawn & Message Members (Zero Polling)
- Check `rex-ade status` first to see who is already active in this tab. Reuse live teammates and do not duplicate roles.
- Spawn only the roles you need into the sidebar slot pool (dynamically resolves session override > project team):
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
Each task tab is persisted in `registry.json` with its session-level `team_file` binding, layout snapshot, and linked native agent session IDs. In an interactive Rex pane, `rex-ade manage` (or the default `ctrl+a>a` shortcut, or `rex-ade tasks`) opens a floating Projects & Tasks manager in the center of the window that supports mouse clicks/double-clicks and keyboard actions: resume (or fresh resume), rename, archive, delete, and open/forget projects. Users can also inspect bound sessions and active team scope with `rex-ade task show <task>`, rename/archive/delete with `rex-ade task rename|archive|delete`, read a plain table with `rex-ade tasks --table` (or `--json`), and reopen a closed tab with `rex-ade resume [task]` (automatically restoring the layout and resuming each agent's chat session where supported).

Default Rex shortcuts registered by the plugin: `ctrl+a>a` (Manage Projects & Tasks), `ctrl+a>l` (Tasks), `ctrl+a>r` (Resume Task), `ctrl+a>p` (Open Project), `ctrl+a>e` (Edit Team), `ctrl+a>s` (Status), `ctrl+a>w` (Team Workflow). Override or disable them via `require("plugins.rex-ade").setup({ keybindings = { ... } })` or `keybindings = false`.
