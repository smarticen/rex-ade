# rex-ade

[English](README.md) · [使用指南](docs/usage.md) · [架构](docs/architecture.md) · [参与贡献](CONTRIBUTING.md) · [安全说明](SECURITY.md) · [MIT](LICENSE)

在一个 [Rex](https://www.superlogical.com/rex/docs) 标签页里，让多个本地编程 Agent 像群聊成员一样协作。团队配置采用**项目级默认 + 会话级覆盖**两层管理：为项目打开新任务标签页时默认直接复用项目级 `team.md`；尚未创建时则以空白群聊启动默认主控（`@lead`，优先 `codex`），并附带内嵌 [Skill](skill/SKILL.md)。只有在你明确要求为当前任务另建团队时，才创建当前标签页独立的会话级 `team.md`。

> [!WARNING]
> 默认主控请求全权限。Codex 会跳过审批并关闭沙箱，Claude Code 和 Antigravity 会跳过权限确认。审查角色也可能写入文件。请只在可信项目中使用，或在启动前[配置受限权限](docs/usage.md)。

## 一键安装

只需一条命令即可自动完成二进制安装、Skill 与状态钩子部署、Rex 插件配置、shell `PATH` 写入以及 `rex config reload`：

```sh
curl -fsSL https://raw.githubusercontent.com/smarticen/rex-ade/main/install.sh | sh
```

安装脚本会优先下载带校验的预编译 Release 二进制；若暂无对应 Release 且本地安装了 Go 1.19+，会自动回退为源码编译安装。也可以从本地仓库或 Go 安装：

```sh
# 在本地克隆目录中运行
./install.sh

# 或通过 go install 直接安装（二进制内嵌运行时资源，启动时自动补全）
go install github.com/smarticen/rex-ade/cmd/rex-ade@latest
rex-ade setup
```

如需卸载：

```sh
curl -fsSL https://raw.githubusercontent.com/smarticen/rex-ade/main/install.sh | sh -s -- --uninstall
```

## 快速开始

在 Rex 中新建标签页，进入你的项目目录（单仓库或多仓库工作区），运行：

```sh
rex-ade start
```

标签页会自动形成清晰的三栏布局：

- **最左侧窄侧边栏（`workflow`）**：实时运行 `rex-ade board`（默认宽度占比 `16%`），展示项目仓库与分支、**当前标签页已启动的活跃成员**及协作流程。若项目级 `team.md` 已存在则立即展示其团队流程；否则显示 `@lead` 与 `(no team.md yet)`，并在编写后自动刷新（若存在会话级覆盖则优先展示会话级）。
- **中间主工作区（主控）**：项目级 `team.md` 存在时按其中配置的 `lead` 启动，否则启动默认主控 `@lead`（优先 `codex`），内嵌团队编排 Skill。原启动终端会在成功启动后自动关闭（传入 `--keep-shell` 可将其保留在最右侧）。
- **右侧成员列**：由主控拉起的队友在主控右侧展开，形成 `[ workflow 侧边栏 | 主控（居中主区） | 成员列 ]`，同时保持左侧栏窄宽度。

常用可选参数：

```sh
rex-ade start @api_dev                           # 直接复用项目级 team.md 并预启动成员
rex-ade start --team /path/to/team.md @api_dev   # 为当前任务显式指定团队文件并预启动成员
rex-ade start --name auth-fix                    # 为当前任务命名，便于后续管理与恢复
rex-ade start --board-ratio 18                   # 调整最左侧流程侧边栏宽度占比（10..45%，默认 16）
rex-ade start --keep-shell                       # 在最右侧保留原启动终端窗格
rex-ade start --no-board                         # 跳过打开最左侧流程侧边栏
```

不小心手动关闭了标签页？可以直接管理任务并原样恢复布局和 Agent 会话：

```sh
rex-ade manage                      # 在当前窗口中间打开悬浮的项目/任务管理器（点击或按键：恢复、重命名、归档、删除、打开项目）
rex-ade resume                      # 打开已关闭任务的悬浮选择器（在 Rex 外回退为当前终端内的交互界面）
rex-ade resume auth-fix             # 按名称或 ID 恢复原布局并重连各 Agent 会话
rex-ade tasks                       # 在交互式 Rex 终端中打开悬浮管理器；--json 或 --table 仍输出表格
rex-ade task show auth-fix          # 查看布局快照及每个成员关联的 Agent Session ID
rex-ade task rename auth-fix v2     # 重命名任务
rex-ade task archive auth-fix       # 归档已完成的任务
rex-ade task delete auth-fix        # 删除任务记录
```

### 快捷键与悬浮管理面板

Rex 插件会注册以下默认快捷键（可单独覆盖，或传 `keybindings = false` 只保留命令面板）：

| 快捷键 | 动作 |
| --- | --- |
| `ctrl+a>a` | ADE: Manage Projects & Tasks — 窗口中居中的悬浮管理面板 |
| `ctrl+a>l` | ADE: Tasks — 悬浮管理面板（任务页） |
| `ctrl+a>r` | ADE: Resume Task — 悬浮管理面板（已关闭任务） |
| `ctrl+a>p` | ADE: Open Project — 打开或聚焦当前项目对应的 Session |
| `ctrl+a>e` | ADE: Edit Team — 在新标签页编辑 `team.md` |
| `ctrl+a>s` | ADE: Status — 在新标签页查看成员与程序状态 |
| `ctrl+a>w` | ADE: Team Workflow — 在新标签页查看实时协作流程 |

```lua
-- ~/.config/rex/init.lua
require("plugins.rex-ade").setup({
  keybindings = { manage = "ctrl+b>a" }, -- 单独覆盖某个快捷键
})
-- 或：require("plugins.rex-ade").setup({ keybindings = false })
```

`rex-ade manage` 通过 Rex 的 `session.new_layer` 在当前窗口正中打开一个悬浮窗格，运行交互式管理器：可在 **Tasks** 与 **Projects** 之间切换、搜索与预览，点击行或底部按钮（Tasks 页 `r`/`a`/`d` 重命名/归档/删除，Projects 页 `o`/Enter 打开、`f` 移除项目记录）。在 Rex 外运行时会回退为当前终端内的同一 TUI；在交互式 Rex 终端里直接运行 `rex-ade tasks` 或 `rex-ade resume` 也会复用该悬浮面板（`rex-ade tasks --json`/`--table` 保持表格输出，`rex-ade resume --table` 使用行内选择器）。

从悬浮管理器恢复的任务一律在项目 Session 的新标签页中打开。显式运行 `rex-ade resume [task]`（或 `--table` 行内选择器）时会智能选择打开方式：在空标签页内运行时原地恢复（类似 `rex-ade start`），在已有团队的标签页或 Rex 外运行时自动在对应项目 Session 中新建标签页恢复（可用 `--here` / `--new-tab` 显式指定）。默认只恢复关闭标签页前仍存活的窗格（传入 `--all-panes` 可同时拉起更早单独关闭的成员），并自动关联恢复 Claude Code（`--session-id`/`--resume`）、Codex（`codex resume`）、Pi（`--session`）、OpenCode（`-s`）和 Antigravity（`--resume`）的会话聊天；若某个窗格尚未产生对话记录，会自动降级为新会话启动而不阻塞恢复。

直接描述需求即可——你可以要求 `@lead` 按你的说明组建团队，也可以直接丢给它复杂任务让它自己根据 Skill 组建：

> 帮我做一个跨仓库的取消订单功能。请按 `backend` 开发、`frontend` 开发和只读评审三个角色创建团队，让它们直接商量接口边界并跑完测试。

下一轮可以在同一标签页继续追加需求，复用原团队上下文。

## 项目级与会话级分层 `team.md`

所有 `team.md` 均保存在项目 Git 仓库之外的 `~/.config/rex-ade/teams/`，分两层管理：

- **项目级（默认）**：`~/.config/rex-ade/teams/<project>.md`（`$REX_ADE_PROJECT_TEAM_FILE`），为项目新建任务标签页时默认直接复用。
- **会话/任务级（按需覆盖）**：`~/.config/rex-ade/teams/<project>--<task>.md`（`$REX_ADE_TASK_TEAM_FILE`），仅在明确要求为当前任务单建团队时创建（通过 `--scope session` 或 `--team FILE`）。
- **解析与修改优先级**：当前任务存在会话级 `team.md` 时优先读取和修改会话级；否则使用项目级；两者都不存在时默认操作项目级（除非显式指定 `--scope session`）。
- 使用 `rex-ade team path`、`rex-ade team edit`、`rex-ade team validate`、`rex-ade team member set|rm`、`rex-ade team history` 和 `rex-ade team undo` 查看、修改、校验或回滚（可用 `--scope project|session` 或 `--file <path>` 显式指定目标）。

`team.md` 示例：

```yaml
---
version: 1
layout:
  mode: sidebar
  max_panes: 3
  default_worktree: false
  board_ratio: 16          # 已有 team.md（项目级或会话级）生效时，设为 board: false 可关闭流程窗格
lead: lead
members:
  lead:
    harness: codex
    model: default
    reasoning: high
    permission: full
    lifecycle: teammate
    role: 主控架构师与任务调度者
  api_dev:
    harness: claude
    model: default
    reasoning: medium
    permission: full
    lifecycle: teammate
    repo: backend          # 多仓库工作区可选子仓库路径
    role: 功能实现与单元测试
  reviewer:
    harness: codex
    model: default
    reasoning: xhigh
    permission: full
    lifecycle: teammate
    readonly: true
    role: 代码评审与边界问题审计
workflow:
  - "user -> lead: requirements & delivery"
  - "lead -> api_dev: assign & scope"
  - "api_dev <-> reviewer: discuss & review"
  - "reviewer -> lead: review verdict"
---
```

`workflow:` 支持简洁箭头语法（`->`、`<->`、`→`、`↔`，可选 `: label` 或 `| label` 说明）以及结构化字段（`from`、`to`、`label`/`via`/`note`、`bidirectional`/`mode`）。若已编写的 `team.md` 省略了 `workflow:`，`rex-ade board` 会从 `lead` 到各成员自动推导基础协作流。

## 协作方式

- 一个标签页对应一个团队。成员通过 `@角色` 互相发消息，也可以向全组广播。
- 只有需要时才创建成员。重复邀请同一角色会复用当前标签页的长驻窗格。
- 通过 CLI、启动提示词和内嵌 [Skill](skill/SKILL.md) 协调工作，无需常驻守护进程或 MCP，不会改写本地 Agent 的全局配置。
- 默认共享工作目录，适合按文件分工。需要独立分支时请先阅读 [Worktree 说明](docs/usage.md)。

可选的命令面板、权限、消息恢复和卸载步骤见[使用指南](docs/usage.md)。提交问题前请阅读[安全说明](SECURITY.md)。
