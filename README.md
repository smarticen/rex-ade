# rex-ade

[简体中文](README.zh-CN.md) · [Usage Guide](docs/usage.md) · [Architecture](docs/architecture.md) · [Contributing](CONTRIBUTING.md) · [Security](SECURITY.md) · [MIT](LICENSE)

Run a dynamic team of local coding agents in one [Rex](https://www.superlogical.com/rex/docs) tab. Every new task tab starts as an isolated **blank group chat** with only the default lead agent (`@lead`, preferring `codex`) and a skill that teaches it how to author a per-task `team.md` on demand—either following your instructions or autonomously for complex tasks—with a compact live workflow pane on the left.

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

- **Leftmost narrow sidebar (`workflow`)**: live `rex-ade board` view (default `16%` width) showing project repositories & branches, **only the active members currently in this tab** (starting with `@lead` only and `(no team.md yet)`), active collaboration routes, and recent messages. Roles and routes appear dynamically once `@lead` authors and validates this tab's `team.md`.
- **Main center pane (`@lead`)**: default lead agent (prefers `codex` when installed) equipped with the dynamic `SKILL.md`. Handles simple requests directly, or writes this tab's isolated `team.md` and spawns teammates when needed. The original launcher shell pane closes automatically on success (pass `--keep-shell` to keep it on the right).
- **Right column (spawned teammates)**: peers spawned by `@lead` open to the right of `@lead`, forming `[ workflow | @lead (center) | teammates ]` while keeping the sidebar narrow.

Optional flags:

```sh
rex-ade start --team /path/to/team.md @api_dev   # Opt in to an explicit team.md and pre-spawn roles
rex-ade start --name auth-fix                    # Give this task a friendly name for resume & task management
rex-ade start --board-ratio 18                   # Adjust leftmost workflow sidebar width (10..45%, default 16)
rex-ade start --keep-shell                       # Keep the original launcher shell pane on the right
rex-ade start --no-board                         # Skip opening the leftmost workflow sidebar
```

Closed a tab by accident and want to pick up where you left off?

```sh
rex-ade resume                      # Interactive task picker (arrows/click/scroll, search, preview, rename/archive/delete)
rex-ade resume auth-fix             # Restore layout and reattach agent chat sessions by name/ID
rex-ade tasks                       # List active and closed tasks across projects (--here for current dir, --all to include archived)
rex-ade task show auth-fix          # Inspect layout snapshot and bound agent session IDs
rex-ade task rename auth-fix v2     # Rename a task
rex-ade task archive auth-fix       # Archive a finished task
rex-ade task delete auth-fix        # Remove a task record
```

When restoring a closed task, `rex-ade resume` restores in-place if run in an empty Rex tab (or opens a new tab in the project session if run from a busy tab or outside Rex; override with `--here` / `--new-tab`), restores only panes that were still alive before tab close (pass `--all-panes` to include previously closed panes), and automatically reattaches native chat sessions for Claude Code (`--session-id`/`--resume`), Codex (`codex resume`), Pi (`--session`), OpenCode (`-s`), and Antigravity (`--resume`). If a pane has no persisted conversation yet, it falls back cleanly to a fresh launch.

Then describe what you want—either a simple request, an explicit team request, or a complex task where `@lead` designs the team itself:

> Build a cross-repo checkout cancellation feature. Create a team with a backend dev in `backend/`, a frontend dev in `frontend/`, and a read-only reviewer, then have them coordinate API edge cases and verify tests.

Keep the panes open to follow up with the same team in the next round.

## Dynamic per-task workflow (`team.md`)

There is **no default team** and no shared project-wide `team.md`. Every task tab gets its own isolated `$REX_ADE_TEAM_FILE` under `~/.config/rex-ade/teams/<project>--<task>.md`, created only when a task needs teammates:

- Ask `@lead` to create a team matching your description, or let `@lead` design one autonomously using the embedded [Skill](skill/SKILL.md).
- Inspect, edit, validate, or roll back the current tab's file with `rex-ade team path`, `rex-ade team edit`, `rex-ade team validate`, `rex-ade team member set|rm`, `rex-ade team history`, and `rex-ade team undo` (pass `--file <path>` outside a tab).

Example `team.md` written by `@lead` for a specific task:

```yaml
---
version: 1
layout:
  mode: sidebar
  max_panes: 3
  default_worktree: false
  board_ratio: 16          # set board: false to disable the workflow pane when launched with --team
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
