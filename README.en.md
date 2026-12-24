# rex-ade

[简体中文](README.md) · [Contributing](CONTRIBUTING.md) · [Security](SECURITY.md) · [MIT](LICENSE)

Run a persistent team of local coding agents in one [Rex](https://www.superlogical.com/rex/docs) tab. Start the coordinator, describe the change, and let teammates discuss it directly. Keep the panes open to continue with the same conversations.

> [!WARNING]
> Default roles request full permissions. Codex runs without a sandbox or approval prompts. Claude Code and Antigravity skip permission checks. Even reviewers can modify files. Use trusted projects or set a lower permission level before starting.

## Quick start

Install Go 1.19+, Make, Git, Rex and a signed-in Codex CLI. Live testing used macOS and Rex 1.0.1.

```sh
git clone https://github.com/smarticen/rex-ade.git
cd rex-ade
make install-plugin
export PATH="$HOME/.local/bin:$PATH"
rex-ade doctor
```

Keep `~/.local/bin` on PATH in new shells. Open a Rex tab, change to your project and run `rex-ade start`. Ask the coordinator to implement a feature with a coder, arrange a peer review, and verify the result. Follow up in the same tab to reuse the team.

For a restricted team, run `rex-ade team init` and `rex-ade team edit` before starting. Set `permission: readonly` for each Codex role and run `rex-ade team validate`. Restricted agents may be unable to use Rex or write state. Check the actual flags of other CLIs before relying on their restrictions.

The plugin uses CLI commands, startup instructions and a local [Skill](skill/SKILL.md). No global agent configuration changes or persistent service are required. Teammates share the working directory by default. Messages and results are stored locally in plaintext. See the [usage guide](docs/usage.md) and [architecture](docs/architecture.md) in Chinese.
