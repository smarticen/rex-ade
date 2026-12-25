# 使用指南

[返回中文首页](../README.zh-CN.md) · [English README](../README.md) · [协作架构](architecture.md)

## 安装与检查

推荐使用一键安装脚本完成二进制、Skill、状态钩子、Rex 插件、`PATH` 和 `rex config reload` 的配置：

```sh
curl -fsSL https://raw.githubusercontent.com/smarticen/rex-ade/main/install.sh | sh
```

也可在本地仓库中执行 `./install.sh`，或使用 `go install github.com/smarticen/rex-ade/cmd/rex-ade@latest` 后运行 `rex-ade setup`（二进制内嵌了运行时资源，`rex-ade start` 和 `rex-ade watch` 在资源缺失时也会自动补全）。

支持常用脚本选项：`--prefix DIR`、`--version TAG`、`--from-source`、`--no-path`、`--no-rex-config`、`--dry-run`、`--uninstall`。若从源码使用 `make install-plugin` 安装，请保持 Make 的 `ADE_CONFIG_DIR` 与运行时的 `REX_ADE_CONFIG_DIR` 一致。

在 Rex 终端运行 `rex version`、`rex-ade version` 和 `rex-ade doctor`。检测成功仅代表找到了可执行文件。模型、登录状态和 CLI 版本仍会影响启动。

## 团队与权限

没有团队文件时使用内存中的默认角色，成员与协调者使用同一 CLI。需要指定模型、混合 CLI、子仓库或自定义协作流程时，在目标项目根目录执行以下命令。

```sh
rex-ade team init
rex-ade team path
rex-ade team edit
rex-ade team validate
```

[团队模板](../templates/default-team.md)展示字段结构，包括：

- `layout.board`: 设为 `false` 可默认关闭 `rex-ade start` 打开的最左侧流程窗格（默认为 `true`）。
- `layout.board_ratio`: 最左侧流程侧边栏宽度百分比，范围 `10..45`，默认 `16`。
- `workflow`: 标准化协作流向列表。支持箭头写法（`"architect -> coder: assign & scope"`、`"coder <-> reviewer: discuss & review"`，兼容 `→`/`↔` 与 `|` 分隔说明）和结构化写法（`from`、`to`、`label`/`via`/`note`、`bidirectional`/`mode`）。`rex-ade team validate` 会检查端点是否存在、禁止自环与对 `all` 使用双向箭头。

把模型改为账号可用的名称。需要自定义启动参数时，参考 [harnesses.toml](../templates/harnesses.toml)。

| 权限 | 启动行为 |
| --- | --- |
| `full` | 请求 CLI 支持的最高权限。Codex 禁用沙箱和审批。OpenCode 的 `--auto` 仍尊重显式拒绝。 |
| `native` | 不额外传递权限参数，使用 Agent 自身设置。 |
| `readonly` | 请求只读模式。未配置对应参数的 CLI 无法保证只读。 |
| `auto` | 按各 CLI 的自动审批参数启动。 |
| `collaborate` | 标准 Codex 命令专用，允许工作区写入和联网，关闭逐次审批。 |

权限在进程启动时确定。修改配置后，已打开的成员不会自动切换权限。Codex、Claude Code 和 Pi 内置启动提示词适配。其他 CLI 可能需要自定义上下文参数。Windows 已做交叉编译检查，安装脚本使用 POSIX shell。

## 日常使用

新标签页中运行 `rex-ade start`，会先将协调者拆到原终端左侧，再在协调者左侧打开窄宽度 `workflow` 侧边栏（默认 `16%`，运行 `rex-ade board`，仅显示当前标签页已启动成员与相关协作流，首次启动默认只有协调者），并自动关闭原启动终端让协调者占据主工作区。后续由协调者拉起的成员会在协调者右侧展开，形成 `[ workflow | @architect（居中主区） | 成员列 ]`，并通过 `session.resize_pane` 维持侧边栏和主区比例。`rex-ade start @coder` 会同时打开指定队友；`--board-ratio 18` 可调整左侧宽度，`--keep-shell` 可在最右侧保留原终端，`--no-board` 可跳过打开流程侧边栏。以下命令供 Agent 或排障使用。

| 命令 | 用途 |
| --- | --- |
| `rex-ade board [--once] [--json]` | 打开或导出当前标签页的仓库、成员与协作流程面板 |
| `rex-ade setup` | 重新部署内嵌的 Skill、状态钩子与 Rex Lua 插件 |
| `rex-ade status --json` | 查看注册成员与实时程序状态 |
| `rex-ade spawn @coder` | 邀请或复用当前页成员 |
| `rex-ade send @coder "请核对接口"` | 发送单行私聊 |
| `rex-ade say "接口已冻结"` | 向其他在线成员广播 |
| `rex-ade chat` | 查看当前页群消息和自己的私聊 |
| `rex-ade inbox` / `rex-ade history` | 查看本地待处理消息和交付记录 |

`layout.max_panes` 限制成员数，不计协调者和最左侧流程窗格。长驻模式交付后保留窗格，结束协作时在 Rex 中手动关闭。关闭进程后不保证恢复对话。旧版 `delegate` 用于一次性任务。

## 工作目录与恢复

默认共享工作目录。并行修改时先约定文件归属。单仓库可以设置 `layout.default_worktree: true`，成员可以设置 `worktree: isolated`。Worktree 位于仓库下的 `.worktrees`，分支以 `ade/` 开头。独立分支需自行审查和合并。关闭窗格不会删除分支。

收件人忙时，发送端通过 Rex 事件等待投递，最长 90 秒。成员无需主动监听。状态不明或超时，消息保留在队列。确认目标空闲后可运行 `rex-ade flush --block BLOCK_ID`。若状态为 `uncertain`，先查看收件窗格，再用 `rex-ade resolve ID submitted` 或 `rex-ade resolve ID cancelled` 核对，避免重复发送。

## 卸载

可运行 `./install.sh --uninstall` 或 `curl -fsSL https://raw.githubusercontent.com/smarticen/rex-ade/main/install.sh | sh -s -- --uninstall`，自动移除二进制、Rex 插件目录及安装器写入的 `PATH` 行。随后移除自己在 `~/.config/rex/init.lua` 中保留的 `require("plugins.rex-ade").setup({})` 并重新加载 Rex。备份团队配置和本地消息后，再决定是否删除对应的配置与状态目录。
