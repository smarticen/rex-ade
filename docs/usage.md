# 使用指南

[返回首页](../README.md) · [协作架构](architecture.md)

## 安装与检查

`make install-plugin` 将 CLI 装到 `~/.local/bin`，将 Lua 文件装到 `~/.config/rex/plugins/rex-ade`，将 Skill 和事件脚本装到 `~/.config/rex-ade`。安装会覆盖同名插件文件。使用自定义路径时，请让 Make 的 `ADE_CONFIG_DIR` 与运行时的 `REX_ADE_CONFIG_DIR` 一致。

CLI 可以独立启动。要启用 Rex 命令面板，在 `~/.config/rex/init.lua` 中加入以下一行，再运行 `rex config reload`。

```lua
require("plugins.rex-ade").setup({})
```

在 Rex 终端运行 `rex version` 和 `rex-ade doctor`。检测成功仅代表找到了可执行文件。模型、登录状态和 CLI 版本仍会影响启动。

## 团队与权限

没有团队文件时使用内存中的默认角色，成员与协调者使用同一 CLI。需要指定模型或混合 CLI 时，在目标项目根目录执行以下命令。

```sh
rex-ade team init
rex-ade team path
rex-ade team edit
rex-ade team validate
```

[团队模板](../templates/default-team.md)展示字段结构。把模型改为账号可用的名称。需要自定义启动参数时，参考 [harnesses.toml](../templates/harnesses.toml)。

| 权限 | 启动行为 |
| --- | --- |
| `full` | 请求 CLI 支持的最高权限。Codex 禁用沙箱和审批。OpenCode 的 `--auto` 仍尊重显式拒绝。 |
| `native` | 不额外传递权限参数，使用 Agent 自身设置。 |
| `readonly` | 请求只读模式。未配置对应参数的 CLI 无法保证只读。 |
| `auto` | 按各 CLI 的自动审批参数启动。 |
| `collaborate` | 标准 Codex 命令专用，允许工作区写入和联网，关闭逐次审批。 |

权限在进程启动时确定。修改配置后，已打开的成员不会自动切换权限。Codex、Claude Code 和 Pi 内置启动提示词适配。其他 CLI 可能需要自定义上下文参数。Windows 已做交叉编译检查，安装脚本使用 POSIX shell。

## 日常使用

新标签页中运行 `rex-ade start`，之后直接描述需求。`rex-ade start @coder` 会同时打开指定队友。以下命令供 Agent 或排障使用。

| 命令 | 用途 |
| --- | --- |
| `rex-ade status --json` | 查看注册成员与实时程序状态 |
| `rex-ade spawn @coder` | 邀请或复用当前页成员 |
| `rex-ade send @coder "请核对接口"` | 发送单行私聊 |
| `rex-ade say "接口已冻结"` | 向其他在线成员广播 |
| `rex-ade chat` | 查看当前页群消息和自己的私聊 |
| `rex-ade inbox` / `rex-ade history` | 查看本地待处理消息和交付记录 |

`layout.max_panes` 限制成员数，不计协调者。长驻模式交付后保留窗格，结束协作时在 Rex 中手动关闭。关闭进程后不保证恢复对话。旧版 `delegate` 用于一次性任务。

## 工作目录与恢复

默认共享工作目录。并行修改时先约定文件归属。单仓库可以设置 `layout.default_worktree: true`，成员可以设置 `worktree: isolated`。Worktree 位于仓库下的 `.worktrees`，分支以 `ade/` 开头。独立分支需自行审查和合并。关闭窗格不会删除分支。

收件人忙时，发送端通过 Rex 事件等待投递，最长 90 秒。成员无需主动监听。状态不明或超时，消息保留在队列。确认目标空闲后可运行 `rex-ade flush --block BLOCK_ID`。若状态为 `uncertain`，先查看收件窗格，再用 `rex-ade resolve ID submitted` 或 `rex-ade resolve ID cancelled` 核对，避免重复发送。

## 卸载

移除自己添加的 Lua 加载行并重新加载 Rex。按安装路径移除 `rex-ade` 二进制和插件目录。备份团队配置和本地消息后，再决定是否删除对应的配置与状态目录。
