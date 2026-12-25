# rex-ade

[简体中文](README.zh-CN.md) · [Usage Guide](docs/usage.md) · [Architecture](docs/architecture.md) · [Contributing](CONTRIBUTING.md) · [Security](SECURITY.md) · [MIT](LICENSE)

Run a persistent team of local coding agents in one [Rex](https://www.superlogical.com/rex/docs) tab. Start the coordinator, describe your goal, and let teammates discuss interfaces, report progress, and review each other's changes directly—with a compact live workflow pane on the left showing repositories, tab members, and collaboration routes from `team.md`.

> [!WARNING]
> Default roles request full permissions. Codex runs without a sandbox or approval prompts. Claude Code and Antigravity skip permission checks. Even reviewers can modify files. Use trusted projects or [configure restricted permissions](docs/usage.md) before starting.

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

- **Leftmost narrow sidebar (`workflow`)**: live `rex-ade board` view (default `16%` width) showing project repositories & branches, **only the active members currently in this tab** (starting with `@architect` only), active collaboration routes, and recent messages. Teammates appear dynamically as the lead spawns them.
- **Main center pane (`@architect`)**: coordinator agent occupies the primary workspace. The original launcher shell pane closes automatically on success (pass `--keep-shell` to keep it on the right).
- **Right column (spawned teammates)**: peers spawned by the lead open to the right of `@architect`, forming `[ workflow | @architect (center) | teammates ]` while keeping the sidebar narrow.

Optional flags:

```sh
rex-ade start @coder @reviewer      # Start coordinator and specific teammates immediately
rex-ade start --name auth-fix       # Give this task a friendly name for resume & task management
rex-ade start --board-ratio 18      # Adjust leftmost workflow sidebar width (10..45%, default 16)
rex-ade start --keep-shell          # Keep the original launcher shell pane on the right
rex-ade start --no-board            # Skip opening the leftmost workflow sidebar
```

Closed a tab by accident and want to pick up where you left off?

```sh
rex-ade resume                      # Resume the closed task (interactive picker if multiple)
rex-ade resume auth-fix             # Restore layout and reattach agent chat sessions by name/ID
rex-ade tasks                       # List active and closed tasks with linked session counts
rex-ade task show auth-fix          # Inspect layout snapshot and bound agent session IDs
rex-ade task rename auth-fix v2     # Rename a task
rex-ade task archive auth-fix       # Archive a finished task
rex-ade task delete auth-fix        # Remove a task record
```

When restoring a closed task, `rex-ade resume` restores in-place if run in an empty Rex tab (or opens a new tab in the project session if run from a busy tab or outside Rex; override with `--here` / `--new-tab`), restores only panes that were still alive before tab close (pass `--all-panes` to include previously closed panes), and automatically reattaches native chat sessions for Claude Code (`--session-id`/`--resume`), Codex (`codex resume`), Pi (`--session`), OpenCode (`-s`), and Antigravity (`--resume`). If a pane has no persisted conversation yet, it falls back cleanly to a fresh launch.

Then describe what you want:

> Add a flag to the expense summary tool to count positive amounts only. Have coder and reviewer confirm edge cases directly, and verify with regression tests.

Keep the panes open to follow up with the same team in the next round.

## Standardized collaboration workflow (`team.md`)

Run `rex-ade team init`, `rex-ade team edit`, and `rex-ade team validate` to customize roles, repositories, pane width, and explicit collaboration routes:

```yaml
---
version: 1
layout:
  mode: sidebar
  max_panes: 3
  default_worktree: false
  board_ratio: 16          # set board: false to disable the workflow pane
lead: architect
members:
  architect:
    harness: codex
    model: gpt-5.3-codex
    reasoning: high
    permission: full
    lifecycle: teammate
    role: Coordinator & architect
  coder:
    harness: claude
    model: claude-sonnet-4-6
    reasoning: medium
    permission: full
    lifecycle: ephemeral
    repo: backend          # optional sub-repo in multi-repo workspaces
    role: Implementation & tests
  reviewer:
    harness: codex
    model: gpt-5.3-codex
    reasoning: xhigh
    permission: full
    lifecycle: ephemeral
    readonly: true
    role: Review & edge-case audit
workflow:
  - "user -> architect: requirements & delivery"
  - "architect -> coder: assign & scope"
  - "architect -> reviewer: review criteria"
  - "coder <-> reviewer: discuss & review"
  - "reviewer -> architect: review verdict"
---
```

The `workflow:` list supports arrow syntax (`->`, `<->`, `→`, `↔` with optional `: label` or `| label`) as well as structured entries (`from`, `to`, `label`/`via`/`note`, `bidirectional`/`mode`). When `workflow:` is omitted, `rex-ade board` synthesizes a clean default flow from `lead` and `members`.

## How collaboration works

- **One tab, one team**: teammates message peers directly with `@role` or broadcast updates with `rex-ade say`.
- **On-demand panes**: inviting the same role reuses its persistent pane in the current tab.
- **Zero daemon, zero MCP**: coordinates via CLI commands, startup instructions, and the embedded [Skill](skill/SKILL.md) without touching global agent configuration.
- **Shared working directory by default**: assign file ownership or configure isolated Git worktrees per task/member (see [Usage Guide](docs/usage.md)).

Command palette actions, restricted permissions, message recovery, and architecture details are documented in the [Usage Guide](docs/usage.md) and [Architecture](docs/architecture.md) (currently in Chinese). Read [SECURITY.md](SECURITY.md) before reporting issues.
