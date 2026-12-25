# rex-ade

[简体中文](README.zh-CN.md) · [Usage Guide](docs/usage.md) · [Architecture](docs/architecture.md) · [Contributing](CONTRIBUTING.md) · [Security](SECURITY.md) · [MIT](LICENSE)

Run a dynamic team of local coding agents in one [Rex](https://www.superlogical.com/rex/docs) tab. Each project shares a **project-level `team.md`** by default so new task tabs reuse your team immediately; before one is authored, tabs start as a clean group chat with the default lead agent (`@lead`, preferring `codex`), and you can create an isolated **session-level `team.md`** override whenever a specific task needs its own team.

> [!WARNING]
> Default lead permissions request full access. Codex runs without a sandbox or approval prompts. Claude Code and Antigravity skip permission checks. Even reviewers can modify files unless restricted. Use trusted projects or [configure restricted permissions](docs/usage.md) before starting.

## One-command install

Install the binary, embedded skill, Rex Lua plugin, status hook, `PATH` entry, and `rex config reload` in a single step:

```sh
curl -fsSL https://raw.githubusercontent.com/smarticen/rex-ade/main/install.sh | sh
```

The installer downloads a verified prebuilt release when available (or automatically falls back to building from source if Go 1.19+ is installed). For private forks or local checkouts:

```sh
# From a local clone
./install.sh

# Or via Go directly (binary is self-contained and bootstraps runtime assets automatically)
go install github.com/smarticen/rex-ade/cmd/rex-ade@latest
rex-ade setup
```

To uninstall later:

```sh
curl -fsSL https://raw.githubusercontent.com/smarticen/rex-ade/main/install.sh | sh -s -- --uninstall
```

## Quick start

Open a Rex tab inside your project directory (single-repo or multi-repo workspace) and run:

```sh
rex-ade start
```

Your tab is laid out automatically:

- **Leftmost narrow sidebar (`workflow`)**: live `rex-ade board` view (default `16%` width) showing project repositories & branches, **only the active members currently in this tab**, active collaboration routes, and recent messages. If a project-level `team.md` exists, its workflow is shown immediately; otherwise it starts with `@lead` and `(no team.md yet)` and updates live once authored (automatically preferring any session-level override).
- **Main center pane (`@lead` or your configured lead)**: uses the lead from project-level `team.md` when present (or defaults to `@lead`, preferring `codex`) equipped with the embedded `SKILL.md`. Handles simple requests directly, reuses or updates the project team by default, or creates a session-only override when explicitly asked. The original launcher shell pane closes automatically on success (pass `--keep-shell` to keep it on the right).
- **Right column (spawned teammates)**: peers spawned by the lead open to the right of the lead pane, forming `[ workflow | lead (center) | teammates ]` while keeping the sidebar narrow.

Optional flags:

```sh
rex-ade start @api_dev                           # Reuse project-level team.md and pre-spawn roles
rex-ade start --team /path/to/team.md @api_dev   # Override this tab with an explicit team.md file
rex-ade start --name auth-fix                    # Give this task a friendly name for resume & task management
rex-ade start --board-ratio 18                   # Adjust leftmost workflow sidebar width (10..45%, default 16)
rex-ade start --keep-shell                       # Keep the original launcher shell pane on the right
rex-ade start --no-board                         # Skip opening the leftmost workflow sidebar
```

Closed a tab by accident and want to pick up where you left off?

```sh
rex-ade manage                      # Centered floating project & task manager (click/keys: resume, rename, archive, delete, open project)
rex-ade resume                      # Floating manager on closed tasks (falls back to the in-terminal picker outside Rex)
rex-ade resume auth-fix             # Restore layout and reattach agent chat sessions by name/ID
rex-ade tasks                       # Floating manager in interactive Rex terminals; a table with --json or --table
rex-ade task show auth-fix          # Inspect layout snapshot and bound agent session IDs
rex-ade task rename auth-fix v2     # Rename a task
rex-ade task archive auth-fix       # Archive a finished task
rex-ade task delete auth-fix        # Remove a task record
```

### Shortcuts and the floating manager

The Rex plugin registers these default shortcuts (override any entry, or pass `keybindings = false` to keep Command Palette only):

| Shortcut | Action |
| --- | --- |
| `ctrl+a>a` | ADE: Manage Projects & Tasks — centered floating manager |
| `ctrl+a>l` | ADE: Tasks — floating manager, Tasks tab |
| `ctrl+a>r` | ADE: Resume Task — floating manager, closed tasks |
| `ctrl+a>p` | ADE: Open Project — open or focus this project's session |
| `ctrl+a>e` | ADE: Edit Team — edit `team.md` in a new tab |
| `ctrl+a>s` | ADE: Status — teammate and program status in a new tab |
| `ctrl+a>w` | ADE: Team Workflow — live workflow board in a new tab |

```lua
-- ~/.config/rex/init.lua
require("plugins.rex-ade").setup({
  keybindings = { manage = "ctrl+b>a" }, -- override one shortcut
})
-- or: require("plugins.rex-ade").setup({ keybindings = false })
```

`rex-ade manage` opens a centered floating pane in the current Rex window (`session.new_layer`) running the interactive manager. Switch between **Tasks** and **Projects** tabs, search and preview, then click rows or footer buttons (Tasks: `r`/`a`/`d` rename/archive/delete; Projects: `o`/Enter open, `f` forget). Running `rex-ade manage` outside Rex falls back to the same TUI in the current terminal. `rex-ade tasks` and plain `rex-ade resume` reuse the floating manager when run interactively inside a Rex terminal; `rex-ade tasks --json` / `--table` keep the plain table output and `rex-ade resume --table` keeps the inline picker.

Tasks resumed from the floating manager always open in a new tab of the project session. Explicit `rex-ade resume [task]` (or the inline picker via `--table`) restores in-place if run in an empty Rex tab (or opens a new tab in the project session if run from a busy tab or outside Rex; override with `--here` / `--new-tab`), restores only panes that were still alive before tab close (pass `--all-panes` to include previously closed panes), and automatically reattaches native chat sessions for Claude Code (`--session-id`/`--resume`), Codex (`codex resume`), Pi (`--session`), OpenCode (`-s`), and Antigravity (`--resume`). If a pane has no persisted conversation yet, it falls back cleanly to a fresh launch.

Then describe what you want—either a simple request, an explicit team request, or a complex task where `@lead` designs the team itself:

> Build a cross-repo checkout cancellation feature. Create a team with a backend dev in `backend/`, a frontend dev in `frontend/`, and a read-only reviewer, then have them coordinate API edge cases and verify tests.

Keep the panes open to follow up with the same team in the next round.

## Layered team workflow (`team.md`: project default + session override)

`team.md` lives outside your Git repositories under `~/.config/rex-ade/teams/` with two layers:

- **Project-level (default)**: `~/.config/rex-ade/teams/<project>.md` (`$REX_ADE_PROJECT_TEAM_FILE`) — shared and reused automatically whenever you open a new task tab in this project.
- **Session/task-level (override)**: `~/.config/rex-ade/teams/<project>--<task>.md` (`$REX_ADE_TASK_TEAM_FILE`) — created only when you explicitly ask for a separate team for the current task (or pass `--team FILE` / `--scope session`).
- **Priority**: if a session-level `team.md` exists, reading, spawning, board display, and `rex-ade team ...` edits use the session-level file; otherwise they use the project-level file. When neither exists, edits default to the project-level file unless `--scope session` is specified.
- Inspect, edit, validate, or roll back with `rex-ade team path`, `rex-ade team edit`, `rex-ade team validate`, `rex-ade team member set|rm`, `rex-ade team history`, and `rex-ade team undo` (add `--scope project|session` or `--file <path>` to target a specific layer).

Example `team.md`:

```yaml
---
version: 1
layout:
  mode: sidebar
  max_panes: 3
  default_worktree: false
  board_ratio: 16          # set board: false to disable the workflow pane when an existing team.md is active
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
    repo: backend          # optional sub-repo in multi-repo workspaces
    role: Implementation & tests
  reviewer:
    harness: codex
    model: default
    reasoning: xhigh
    permission: full
    lifecycle: teammate
    readonly: true
    role: Review & edge-case audit
workflow:
  - "user -> lead: requirements & delivery"
  - "lead -> api_dev: assign & scope"
  - "api_dev <-> reviewer: discuss & review"
  - "reviewer -> lead: review verdict"
---
```

The `workflow:` list supports arrow syntax (`->`, `<->`, `→`, `↔` with optional `: label` or `| label`) as well as structured entries (`from`, `to`, `label`/`via`/`note`, `bidirectional`/`mode`). When `workflow:` is omitted inside an authored `team.md`, `rex-ade board` synthesizes direct edges from `lead` to each member.

## How collaboration works

- **One tab, one team**: teammates message peers directly with `@role` or broadcast updates with `rex-ade say`.
- **On-demand panes**: inviting the same role reuses its persistent pane in the current tab.
- **Zero daemon, zero MCP**: coordinates via CLI commands, startup instructions, and the embedded [Skill](skill/SKILL.md) without touching global agent configuration.
- **Shared working directory by default**: assign file ownership or configure isolated Git worktrees per task/member (see [Usage Guide](docs/usage.md)).

Command palette actions, restricted permissions, message recovery, and architecture details are documented in the [Usage Guide](docs/usage.md) and [Architecture](docs/architecture.md) (currently in Chinese). Read [SECURITY.md](SECURITY.md) before reporting issues.
