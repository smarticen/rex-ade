# rex-ade

[English](README.md) · [使用指南](docs/usage.md) · [架构](docs/architecture.md) · [参与贡献](CONTRIBUTING.md) · [安全说明](SECURITY.md) · [MIT](LICENSE)

在一个 [Rex](https://www.superlogical.com/rex/docs) 标签页里，让多个本地编程 Agent 像群聊成员一样协作。你只需要启动协调者，描述需求。最左侧窄窗格会实时展示当前项目仓库、标签页成员以及 `team.md` 规定的协作流程；成员可以直接商量接口、报告进度、互相审查，交付后留在原窗格继续下一轮。

> [!WARNING]
> 默认团队请求全权限。Codex 会跳过审批并关闭沙箱，Claude Code 和 Antigravity 会跳过权限确认。审查角色也可能写入文件。请只在可信项目中使用，或在启动前[配置受限权限](docs/usage.md)。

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

- **最左侧窄侧边栏（`workflow`）**：实时运行 `rex-ade board`（默认宽度占比 `16%`），展示项目仓库与分支、**当前标签页已启动的活跃成员**（首次启动默认仅显示 `@architect`）、对应协作流程以及最近消息动态；成员被拉起后动态显示。
- **中间主工作区（`@architect`）**：协调者启动并占据主要视野。原启动终端会在成功启动后自动关闭（传入 `--keep-shell` 可将其保留在最右侧）。
- **右侧成员列**：由协调者拉起的队友在 `@architect` 右侧展开，形成 `[ workflow 侧边栏 | @architect（居中主区） | 成员列 ]`，同时保持左侧栏窄宽度。

常用可选参数：

```sh
rex-ade start @coder @reviewer      # 同时启动指定成员
rex-ade start --name auth-fix       # 为当前任务命名，便于后续管理与恢复
rex-ade start --board-ratio 18      # 调整最左侧流程侧边栏宽度占比（10..45%，默认 16）
rex-ade start --keep-shell          # 在最右侧保留原启动终端窗格
rex-ade start --no-board            # 跳过打开最左侧流程侧边栏
```

不小心手动关闭了标签页？可以直接管理任务并原样恢复布局和 Agent 会话：

```sh
rex-ade resume                      # 恢复最近关闭的任务（多个时交互式选择）
rex-ade resume auth-fix             # 按名称或 ID 恢复原布局并重连各 Agent 会话
rex-ade tasks                       # 查看任务列表、状态、窗格数与已关联会话数
rex-ade task show auth-fix          # 查看布局快照及每个成员关联的 Agent Session ID
rex-ade task rename auth-fix v2     # 重命名任务
rex-ade task archive auth-fix       # 归档已完成的任务
rex-ade task delete auth-fix        # 删除任务记录
```

`rex-ade resume` 会智能选择打开方式：在空标签页内运行时原地恢复（类似 `rex-ade start`），在已有团队的标签页或 Rex 外运行时自动在对应项目 Session 中新建标签页恢复（可用 `--here` / `--new-tab` 显式指定）。默认只恢复关闭标签页前仍存活的窗格（传入 `--all-panes` 可同时拉起更早单独关闭的成员），并自动关联恢复 Claude Code（`--session-id`/`--resume`）、Codex（`codex resume`）、Pi（`--session`）、OpenCode（`-s`）和 Antigravity（`--resume`）的会话聊天；若某个窗格尚未产生对话记录，会自动降级为新会话启动而不阻塞恢复。

直接输入你的需求：

> 给费用汇总工具增加只统计正金额的选项。请让开发和审查成员直接确认边界条件，你补回归测试并验收。

下一轮可以在同一标签页继续追加需求，复用原团队上下文。

## 协作流程规范（`team.md`）

运行 `rex-ade team init`、`rex-ade team edit` 和 `rex-ade team validate` 自定义成员、子仓库、面板宽度与协作流向：

```yaml
---
version: 1
layout:
  mode: sidebar
  max_panes: 3
  default_worktree: false
  board_ratio: 16          # 设为 board: false 可默认关闭流程窗格
lead: architect
members:
  architect:
    harness: codex
    model: gpt-5.3-codex
    reasoning: high
    permission: full
    lifecycle: teammate
    role: 主控架构师与任务调度者
  coder:
    harness: claude
    model: claude-sonnet-4-6
    reasoning: medium
    permission: full
    lifecycle: ephemeral
    repo: backend          # 多仓库工作区可选子仓库路径
    role: 功能实现与单元测试
  reviewer:
    harness: codex
    model: gpt-5.3-codex
    reasoning: xhigh
    permission: full
    lifecycle: ephemeral
    readonly: true
    role: 代码评审与边界问题审计
workflow:
  - "user -> architect: requirements & delivery"
  - "architect -> coder: assign & scope"
  - "architect -> reviewer: review criteria"
  - "coder <-> reviewer: discuss & review"
  - "reviewer -> architect: review verdict"
---
```

`workflow:` 支持简洁箭头语法（`->`、`<->`、`→`、`↔`，可选 `: label` 或 `| label` 说明）以及结构化字段（`from`、`to`、`label`/`via`/`note`、`bidirectional`/`mode`）。省略 `workflow:` 时，`rex-ade board` 会根据 `lead` 和 `members` 自动推导默认协作流。

## 协作方式

- 一个标签页对应一个团队。成员通过 `@角色` 互相发消息，也可以向全组广播。
- 只有需要时才创建成员。重复邀请同一角色会复用当前标签页的长驻窗格。
- 通过 CLI、启动提示词和内嵌 [Skill](skill/SKILL.md) 协调工作，无需常驻守护进程或 MCP，不会改写本地 Agent 的全局配置。
- 默认共享工作目录，适合按文件分工。需要独立分支时请先阅读 [Worktree 说明](docs/usage.md)。

可选的命令面板、权限、消息恢复和卸载步骤见[使用指南](docs/usage.md)。提交问题前请阅读[安全说明](SECURITY.md)。
