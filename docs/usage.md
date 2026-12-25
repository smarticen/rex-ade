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

`rex-ade` 不内置固定默认团队，但支持**项目级默认 + 会话/任务级覆盖**两层 `team.md`（均存放在 `~/.config/rex-ade/teams/`，不污染代码仓库）：

- **项目级（默认）**：`~/.config/rex-ade/teams/<project>.md`（`$REX_ADE_PROJECT_TEAM_FILE`）。只要存在，为该项目打开的新任务标签页默认直接加载并复用，可直接 `rex-ade start @role` 预启动成员；尚未创建时则以空白群聊启动默认主控 `@lead`（优先 `codex`）。
- **会话/任务级（按需覆盖）**：`~/.config/rex-ade/teams/<project>--<task>.md`（`$REX_ADE_TASK_TEAM_FILE`）。仅当用户明确要求为当前任务单独组建团队（或通过 `--team FILE` / `--scope session`）时创建。
- **统一优先级**：读取、拉起成员、workflow 面板与 `rex-ade team ...` 修改均遵循「会话级存在则优先会话级，否则项目级；都不存在时默认操作项目级（除非显式指定 `--scope session`）」。

可以直接告诉主控修改团队，也可以用以下命令查看、编辑、调整或回滚（默认按优先级解析，可用 `--scope project|session` 强制指定层级，或用 `--file <path>` 最高优先级覆盖）：

```sh
rex-ade team path [--scope project|session]
rex-ade team edit [--scope project|session]
rex-ade team validate [--scope project|session]
rex-ade team member set @reviewer --harness codex --model default --reasoning xhigh --readonly
rex-ade team member set @qa --harness claude --model default --scope session
rex-ade team member rm @reviewer
```

`team.md` 的 YAML frontmatter 常用字段：

- `layout.board`: 设为 `false` 可在已有 `team.md`（项目级或会话级）生效启动时关闭最左侧流程窗格（默认为 `true`）。
- `layout.board_ratio`: 最左侧流程侧边栏宽度百分比，范围 `10..45`，默认 `16`（项目级或会话级 `team.md` 生效时均会应用）。
- `workflow`: 标准化协作流向列表。支持箭头写法（`"lead -> api_dev: assign & scope"`、`"api_dev <-> reviewer: discuss & review"`，兼容 `→`/`↔` 与 `|` 分隔说明）和结构化写法（`from`、`to`、`label`/`via`/`note`、`bidirectional`/`mode`）。`rex-ade team validate` 会检查端点是否存在、禁止自环与对 `all` 使用双向箭头。

`model` 可填账号可用的模型名，或填 `default` 使用各 CLI 自身的默认模型。需要自定义启动参数时，参考 [harnesses.toml](../templates/harnesses.toml)。

| 权限 | 启动行为 |
| --- | --- |
| `full` | 请求 CLI 支持的最高权限。Codex 禁用沙箱和审批。OpenCode 的 `--auto` 仍尊重显式拒绝。 |
| `native` | 不额外传递权限参数，使用 Agent 自身设置。 |
| `readonly` | 请求只读模式。未配置对应参数的 CLI 无法保证只读。 |
| `auto` | 按各 CLI 的自动审批参数启动。 |
| `collaborate` | 标准 Codex 命令专用，允许工作区写入和联网，关闭逐次审批。 |

权限在进程启动时确定。修改配置后，已打开的成员不会自动切换权限。Codex、Claude Code 和 Pi 内置启动提示词适配。其他 CLI 可能需要自定义上下文参数。Windows 已做交叉编译检查，安装脚本使用 POSIX shell。

## 日常使用

新标签页中运行 `rex-ade start`：若项目级 `team.md` 已存在，会自动加载其中的主控与流程（并支持直接 `rex-ade start @role` 预启动成员）；若尚不存在，则以空白群聊启动默认主控 `@lead`。两种情况都会先将主控拆到原终端左侧，再在主控左侧打开窄宽度 `workflow` 侧边栏（默认 `16%`，运行 `rex-ade board`），并自动关闭原启动终端让主控占据主工作区。后续拉起的成员会在主控右侧展开，形成 `[ workflow | 主控（居中主区） | 成员列 ]`，并通过 `session.resize_pane` 维持侧边栏和主区比例。如需为当前任务显式指定自定义团队文件，可传 `rex-ade start --team /path/to/team.md @role`；`--board-ratio 18` 可调整左侧宽度，`--keep-shell` 可在最右侧保留原终端，`--no-board` 可跳过打开流程侧边栏。以下命令供 Agent 或排障使用。

| 命令 | 用途 |
| --- | --- |
| `rex-ade start [--name auth-fix] [@role]` | 启动任务标签页（默认复用项目级 `team.md`，不存在时以空白群聊启动） |
| `rex-ade start --team FILE [@role]` | 为当前任务显式加载指定 `team.md` 并可选预启动成员 |
| `rex-ade manage [--tab tasks\|projects] [--scope all\|active\|closed\|here] [--root DIR]` | 在当前 Rex 窗口正中打开悬浮的项目/任务管理面板（`session.new_layer`）；Rex 外回退为当前终端内的同一 TUI；可点击切换 Tasks/Projects 标签、选中行、双击恢复或打开、点击底部按钮（Tasks 页 `r`/`a`/`d` 重命名/归档/删除，Projects 页 `o`/Enter 打开、`f` 移除项目记录） |
| `rex-ade resume [task] [--table]` | 交互式浮层任务选择器（已关闭任务；`--table` 使用行内选择器）或按名称恢复原布局与 Agent 会话（支持方向键、鼠标点击/双击/滚轮、`/` 搜索、右栏预览及 `r`/`a`/`d` 重命名/归档/删除；也支持 `--here`、`--new-tab`、`--last`、`--all`、`--fresh`、`--all-panes`、`--no-board`、`--keep-shell`） |
| `rex-ade tasks [--here] [--all] [--status active|closed|archived] [--json] [--table]` | 交互式 Rex 终端中打开悬浮管理器（默认全部任务）；`--json`/`--table` 或无法无损映射的过滤组合（如 `--status archived`、`--here --status active`）输出任务列表及关联会话数 |
| `rex-ade task show <task>` | 查看任务布局快照、当前生效的 `team.md`（项目级/会话级）与绑定的 Agent Session ID |
| `rex-ade task rename/archive/delete <task>` | 重命名、归档或删除任务记录 |
| `rex-ade board [--team-file FILE] [--once] [--json]` | 打开或导出当前标签页的仓库、成员与生效 `team.md` 协作流程面板 |
| `rex-ade setup` | 重新部署内嵌的 Skill、状态钩子与 Rex Lua 插件 |
| `rex-ade status --json` | 查看注册成员与实时程序状态 |
| `rex-ade spawn @role` | 按「会话级覆盖 > 项目级默认」动态解析 `team.md` 并邀请或复用成员 |
| `rex-ade send @role "请核对接口" [--steer\|--queue]` | 发送单行私聊（默认在支持引擎的 `working` 状态直接 steer 纠偏，`blocked` 自动排队） |
| `rex-ade say "接口已冻结" [--steer\|--queue]` | 向其他在线成员广播 |
| `rex-ade chat` | 查看当前页群消息和自己的私聊 |
| `rex-ade inbox` / `rex-ade history` | 查看本地待处理消息和交付记录 |

`layout.max_panes` 限制成员数，不计协调者和最左侧流程窗格。长驻模式交付后保留窗格，结束协作时在 Rex 中手动关闭。手动关闭标签页后可通过 `rex-ade tasks` 查看任务，并运行 `rex-ade resume [task]` 恢复关闭前的布局与历史聊天（支持 Claude Code `--session-id`/`--resume`、Codex 通过 `CODEX_THREAD_ID` 零开销自动绑定，并在未绑定时按需通过 `state_*.sqlite` 索引反查后执行 `codex resume`、Pi `--session`、OpenCode `-s`、Antigravity `--resume`；未产生对话记录时自动降级为新会话启动）。旧版 `delegate` 用于一次性任务。

## 快捷键与悬浮管理面板

`rex-ade setup` 写出的 Rex 插件默认注册以下快捷键（修改 `~/.config/rex/init.lua` 中的 `require("plugins.rex-ade").setup({...})` 可覆盖或关闭）：

| 快捷键 | 动作 |
| --- | --- |
| `ctrl+a>a` | ADE: Manage Projects & Tasks（`rex-ade manage`，窗口正中悬浮面板） |
| `ctrl+a>l` | ADE: Tasks（悬浮面板，任务页） |
| `ctrl+a>r` | ADE: Resume Task（悬浮面板，已关闭任务） |
| `ctrl+a>p` | ADE: Open Project（打开或聚焦当前项目 Session） |
| `ctrl+a>e` | ADE: Edit Team（新标签页编辑 `team.md`） |
| `ctrl+a>s` | ADE: Status（新标签页查看状态） |
| `ctrl+a>w` | ADE: Team Workflow（新标签页查看协作流程） |

```lua
-- 只覆盖一个快捷键
require("plugins.rex-ade").setup({ keybindings = { manage = "ctrl+b>a" } })
-- 只保留命令面板（不绑定快捷键）
require("plugins.rex-ade").setup({ keybindings = false })
```

管理面板通过 `session.new_layer` 在当前窗口创建 `kind: floating` 的终端块（bounds 居中 `0.08/0.06/0.84/0.88`，标签 `ade-manager`）；再次打开会复用并聚焦已有浮层。面板支持鼠标点击/双击/滚轮：Tasks 页提供 Closed / This Dir / All / Active 过滤、`/` 搜索、右栏预览，以及 Resume / Fresh / Rename / Archive / Delete / Quit 按钮；Projects 页列出已登记项目（名称、根目录、仓库数与任务数、生效 `team.md` 状态），可 Open 或 Forget（从 `projects.json` 移除）。从浮层恢复任务一律在新标签页中恢复，不会破坏浮层所在窗口的布局。

## 工作目录与恢复

默认共享工作目录。并行修改时先约定文件归属。单仓库可以设置 `layout.default_worktree: true`，成员可以设置 `worktree: isolated`。Worktree 位于仓库下的 `.worktrees`，分支以 `ade/` 开头。独立分支需自行审查和合并。关闭窗格不会删除分支。

支持运行中 **Steer** 的引擎（默认 `codex`、`claude`、`pi`，可在 `harnesses.toml` 中通过 `steer = true|false` 配置）在目标处于 `working` 时会直接注入当前轮次以实现及时纠偏；目标处于 `blocked`（等待审批/输入）或不支持 steer 时会自动排队，并通过 Rex 事件等待投递（最长 90 秒）。也可使用 `--queue` 强制等待空闲后再发，或 `--steer` 强制运行中注入。状态不明或超时，消息保留在队列。确认目标空闲后可运行 `rex-ade flush --block BLOCK_ID`。若状态为 `uncertain`，先查看收件窗格，再用 `rex-ade resolve ID submitted` 或 `rex-ade resolve ID cancelled` 核对，避免重复发送。

## 卸载

可运行 `./install.sh --uninstall` 或 `curl -fsSL https://raw.githubusercontent.com/smarticen/rex-ade/main/install.sh | sh -s -- --uninstall`，自动移除二进制、Rex 插件目录及安装器写入的 `PATH` 行。随后移除自己在 `~/.config/rex/init.lua` 中保留的 `require("plugins.rex-ade").setup({})` 并重新加载 Rex。备份团队配置和本地消息后，再决定是否删除对应的配置与状态目录。
