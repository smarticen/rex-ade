# rex-ade

[English](README.en.md) · [使用指南](docs/usage.md) · [架构](docs/architecture.md) · [参与贡献](CONTRIBUTING.md) · [MIT](LICENSE)

在一个 [Rex](https://www.superlogical.com/rex/docs) 标签页里，让多个本地编程 Agent 像群聊成员一样协作。你只需要启动协调者，描述需求。成员可以直接商量接口、报告进度、互相审查，交付后留在原窗格继续下一轮。

> [!WARNING]
> 默认团队请求全权限。Codex 会跳过审批并关闭沙箱，Claude Code 和 Antigravity 会跳过权限确认。审查角色也可能写入文件。请只在可信项目中使用，或在启动前[配置受限权限](docs/usage.md)。

## 快速开始

准备 Go 1.19 或更新版本、Make、Git、Rex 和已登录的 Codex CLI。已在 macOS、Rex 1.0.1 和 Codex 上联调。其他组合见[兼容性说明](docs/usage.md)。

```sh
git clone https://github.com/smarticen/rex-ade.git
cd rex-ade
make install-plugin
export PATH="$HOME/.local/bin:$PATH"
rex-ade doctor
```

把 `~/.local/bin` 加入 shell 的 PATH。在 Rex 新建一个标签页，进入自己的项目，运行以下命令。

```sh
rex-ade start
```

原终端保留，协调者在新窗格里启动。直接输入你的需求。

> 给费用汇总工具增加只统计正金额的选项。请让开发和审查成员直接确认边界条件，你补回归测试并验收。

下一轮可以直接追加需求。

> 让刚才的开发成员补使用示例，原审查员复跑示例，把结果告诉我。

## 协作方式

- 一个标签页对应一个团队。成员通过 `@角色` 互相发消息，也可以向全组广播。
- 只有需要时才创建成员。重复邀请同一角色会复用当前标签页的长驻窗格。
- 插件通过 CLI、[Skill](skill/SKILL.md) 和启动提示词协调工作。无需常驻守护进程或 MCP，插件不会改写本地 Agent 的全局配置。
- 默认共享工作目录，适合按文件分工。需要独立分支时请先阅读 [Worktree 说明](docs/usage.md)。

可选的命令面板、权限、消息恢复和卸载步骤见[使用指南](docs/usage.md)。提交问题前请阅读[安全说明](SECURITY.md)。
