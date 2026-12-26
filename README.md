# rex-ade

[简体中文](README.zh-CN.md) · [Usage](docs/usage.md) · [Architecture](docs/architecture.md) · [Contributing](CONTRIBUTING.md) · [Security](SECURITY.md) · [MIT](LICENSE)

Coordinate local coding agents in one [Rex](https://www.superlogical.com/rex/docs) tab. Follow the workflow on the left, work with the lead in the center and bring in teammates on the right. Press `Ctrl+A` then `A` to choose a project or task in Rex’s native picker.

**No hooks or background daemon.** The plugin registers actions and shortcuts. The sender checks the destination pane in the foreground. When the command exits, retries stop. Task Explorer and the board refresh only while open.

> [!WARNING]
> The default Codex and Claude leads use `full`, which can bypass approvals or sandboxing. Use trusted projects. `readonly: true` describes a review role. The `permission` setting determines the CLI flags. See [permissions and workspaces](docs/usage.md#权限与工作目录).

## Install this checkout

Use Rex, Go 1.27.5 and a local agent CLI that accepts startup instructions. The built-in lead choices are Codex, Claude Code and Pi. Sign in to the CLI before launching a team.

```sh
./install.sh --from-source --no-path
~/.local/bin/rex-ade doctor
```

The installer builds this checkout, installs the binary in `~/.local/bin`, deploys the skill and plugin, adds the Rex import if needed and attempts a config reload. `--no-path` leaves your shell profile untouched. Omit that option to add the directory to `PATH` if needed, or use the absolute path.

For a local build, run `make build` and use `bin/rex-ade`. If you already have the new binary, run `rex-ade setup` to refresh the plugin and skill.

## Start a task

Run this command in a fresh Rex tab in your project directory.

```sh
rex-ade start --name search
```

With no team file, this opens `@lead` and the `workflow` sidebar. New tasks reuse the project team when it exists. You can start working immediately or ask the lead to form a team.

> Implement search suggestions. Have a developer handle the API and keyboard navigation. Ask a reviewer to check empty results and concurrent requests. Run the tests and summarize the results.

The launcher shell closes after the new panes have been verified and saved. Use `--keep-shell` to leave it open.

| Goal | Command |
| --- | --- |
| Start two configured teammates | `rex-ade start --name search @api @reviewer` |
| Choose a team for this task | `rex-ade start --team ./team.md @api` |
| Resize or omit the sidebar | `rex-ade start --board-ratio 20` or `rex-ade start --no-board` |
| Open Task Explorer | `rex-ade manage` |
| Inspect tasks and linked sessions | `rex-ade tasks --table` and `rex-ade task show search` |
| Resume by name or ID | `rex-ade resume search` |
| Restore a layout with new chats | `rex-ade resume search --new-tab --fresh` |

## Navigate Rex

Search for `ADE` in the command palette, or release `Ctrl+A` and press one of these keys.

| Key | Rex action | What it does |
| --- | --- | --- |
| `A` | Projects & Tasks | Choose a project to start a task, or a task to focus, resume, rename or reveal |
| `K` | Quick Switch | Jump straight to a member, project or task |
| `R` | Resume Task | Find and restore a closed task |
| `S` | Team Status | Check the current tab’s members and focus a pane |
| `L` | Open Task Explorer | Browse the collapsible project tree and preview pane layouts |
| `W` | Workflow | See the current workflow in a new tab |
| `P` | Open Current Project | Open the project session for this directory |
| `E` | Edit Team | Edit the effective team file |

The native list groups **tasks under projects**, starting with the current directory. Cancelling a prompt leaves the selection untouched. Choose `Show in Task Explorer` to open the same row in a floating layer. When the native UI is unavailable, project and task actions open the layer and team status opens in a tab.

![Rex Task Explorer with a project tree and the layout of a task on restore](docs/assets/manager.png)

In Task Explorer, select a saved project and press `n` to create a task. Click the triangle or press `Space` to fold a project. Press `z` to fold or expand all, `/` to search and `s` to filter. Use `→` to enter a project or inspect a task, `←` to go back and `?` for actions. Enter or a double-click runs the default action. On the board, click a teammate or use `j` / `k` and Enter to focus. Press `m` to open Task Explorer.

Active tasks focus in place. Restoring a closed task opens a new tab with its lead and the teammates that were still open. Each pane resumes a uniquely identified conversation where possible. A pane with no usable match starts fresh.

## Team and delivery

```sh
rex-ade team path
rex-ade team member set @api --harness codex --model default --permission native --role "API"
rex-ade team validate
rex-ade spawn @api
rex-ade send @api "Check empty search results and report test coverage" --expect-reply
rex-ade chat
```

Teams live under `~/.config/rex-ade/teams/` by default. Use `--scope session` for a task-specific override. Tasks keep separate chat and pane identities. Teammates share files unless assigned independent Git worktrees.

In a managed member pane, `status`, `history` and `inbox` show the current task. Add `--all` to see every task. Outside a managed pane the default is global.

`send`, `reply` and `say` have a 90-second foreground retry budget. Use `--wait 0` for one attempt. `queued` means input is still pending. `submitted` means the terminal received the submission. Run `rex-ade watch 10m` to retry pending queues in the foreground. Check the destination pane before resolving any `uncertain` message.

See the [usage guide](docs/usage.md) for installation options, team files, delivery and upgrade notes, and [contributing](CONTRIBUTING.md) for isolated verification.
