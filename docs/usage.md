# 使用指南

[首页](../README.zh-CN.md) · [架构](architecture.md) · [安全说明](../SECURITY.md)

## 安装和升级

从当前检出目录安装需要 Go 1.27.5。可先查看计划。

```sh
./install.sh --dry-run
./install.sh --from-source --no-path
~/.local/bin/rex-ade doctor
```

安装器默认使用 `~/.local/bin`。`--prefix DIR` 修改目标目录，`--no-path` 跳过 shell 配置，`--no-rex-config` 只安装文件，跳过 Rex 主配置和重新加载。

| 方式 | 命令 |
| --- | --- |
| 仅构建 | `make build` |
| 安装二进制 | `make install` |
| 通过 Go 安装已发布版本 | `go install github.com/smarticen/rex-ade/cmd/rex-ade@latest` |
| 从当前二进制部署插件和 Skill | `rex-ade setup` |
| 部署到其他 Rex 配置目录 | `rex-ade setup --rex-config-dir DIR` |
| 保留 Rex 主配置和当前服务状态 | `rex-ade setup --no-rex-config` |
| 在缺少引擎配置时生成模板 | `rex-ade doctor --write-harnesses` |

`setup` 更新内嵌的 `SKILL.md` 和 Lua 文件。普通启动只补齐缺少的 Skill。自定义 Rex 配置目录不会触发当前服务重载。默认目录下重载未成功时可在 Rex 启动后运行 `rex config reload`。

旧版的状态脚本不再打包、加载或安装。升级保留旧文件，若曾手工引用旧脚本，请移除该自定义引用。正常启动无需修改 Git、代理 CLI 或 shell 的事件处理程序。

## 启动与布局

在一个可用作启动终端的 Rex 窗格内执行下列任一命令。

```sh
rex-ade start --name search --keep-shell
rex-ade start --name api --team ./team.md @coder @reviewer
rex-ade start --board-ratio 20
rex-ade start --no-board
```

默认创建主控和左侧 `workflow`，按需在右侧拆分成员。侧栏默认占 16%，取值 10–45%。默认在新布局登记成功后关闭启动窗格。`--keep-shell` 把它保留在最右侧。已有活动团队的标签页应使用 `spawn` 加入成员。

也可以新建项目会话。在项目根或包含多个 Git 仓库的父目录运行 `rex-ade open .`。`rex-ade task new search` 在项目会话中新建仅含主控的任务标签页。`--dir DIR` 可指定项目，`--worktree` 为单仓库任务创建隔离目录。

任务名支持中文和空格。在同一项目会话中，`task new` 会检查是否已有同名活动任务。不同名称可能生成相似的目录名，任务 ID 始终独立。重命名后仍可按原 ID 操作，例如 `rex-ade task show id:search`。

## Rex 命令面板

在命令面板搜索 `ADE`，或松开 `Ctrl+A` 后按下表第二键。

| 第二键 | 动作 | 用途 |
| --- | --- | --- |
| `A` | `ade_manage` | 在 Projects & Tasks 里选择项目或任务，再选择操作 |
| `K` | `ade_switch` | 直接切换成员、聚焦任务、打开项目、恢复任务或为当前任务改名 |
| `L` | `ade_tasks` | 打开或聚焦当前窗口的 Task Explorer |
| `R` | `ade_resume` | 搜索并恢复可继续的已关闭任务 |
| `P` | `ade_open` | 打开当前项目会话 |
| `E` | `ade_team` | 在新标签页用 `$EDITOR` 编辑当前配置，默认 `vi` |
| `S` | `ade_status` | 查看来源标签页的成员状态，选择成员聚焦，或在新标签页查看详情 |
| `W` | `ade_board` | 在新标签页打开来源标签页的工作流 |

**Projects & Tasks** 把当前目录放在前面，活动和已关闭的任务跟在各自项目下。选择项目后，`Open Project` 打开项目会话，`New Task…` 用 Rex 输入框命名并在项目会话中新建任务。普通终端里的新目录在打开项目或创建任务时才登记。新建任务与 `rex-ade task new` 一样，先启动主控。要接管当前标签页并显示工作流，请用 `rex-ade start`。

选择任务后，可根据当前状态聚焦标签页或成员、恢复对话、使用新对话或重命名。`Show in Task Explorer` 定位到相同的项目或任务。查看归档和完整历史请用 `Ctrl+A L`。

原生选择器和输入框由 [Rex 客户端](https://www.superlogical.com/rex/docs/customize/custom-ui)绘制。取消或超时不会执行动作。原生界面不可用时，项目与任务操作回退到项目树，成员状态在新标签页显示。多客户端共享服务时，其他已连接应用也可能看到提示。列表只传递路径摘要、显示名、成员、状态和选择 ID，消息正文、结果及对话标识留在终端侧。

在 `~/.config/rex/init.lua` 修改已有的加载语句即可覆盖快捷键。

```lua
require("plugins.rex-ade").setup({
  bin = "rex-ade",
  keybindings = { manage = "ctrl+b>a", switch = "ctrl+b>k", status = false },
})
```

`keybindings = false` 只保留命令面板。跨会话聚焦优先使用触发动作的客户端。命令行连接多个应用时可指定 `REX_CLIENT`。如果只连接了服务端，创建仍可能成功，CLI 会单独报告聚焦问题。

### 项目树

`Ctrl+A L` 或 `rex-ade manage` 在每个窗口复用一个名为 `ADE · Task Explorer` 的浮层。`--inside` 在当前终端运行。项目和任务共用一棵树，`--tab projects` 和 `--tab tasks` 只指定初始选中的行。`--scope closed` 可以直接筛选已关闭任务。

![项目和任务示例](assets/manager.png)

| 操作 | 键盘或鼠标 |
| --- | --- |
| 选择 | 单击、`↑` / `↓`、`j` / `k`。回车或双击执行默认动作 |
| 折叠、展开 | 点击 `▾` / `▸` 或按 `Space` 切换当前项目，`z` 切换全部 |
| 深入、返回 | `→` 进入首个任务或打开详情，`←` 逐级返回并可收起项目 |
| 跳转 | `p` 选中父项目，已选中项目时跳到下一个。`t` 进入首个任务 |
| 范围 | 点当前筛选或按 `s` 选择。`1` 已关闭、`2` 当前目录、`3` 全部、`4` 活动。`Tab` / `Shift+Tab` 循环 |
| 查找 | `/` 搜项目、任务、成员、模型或 ID。回车应用，`Esc` 清除并恢复折叠状态 |
| 预览 | 点击最近任务以定位，点击窗格或成员名查看详情 |
| 滚动 | 滚轮、`PgUp` / `PgDn`、`Home` / `End` |
| 当前行操作 | `?` 打开操作菜单。回车执行，`Esc` 返回 |
| 任务 | 回车聚焦或恢复。`f` 用新对话恢复，`r` 重命名，`a` 归档，`d` 删除记录 |
| 已登记项目 | 回车或 `o` 打开，`n` 新建任务，`f` 或 `x` 忘记登记。保留项目文件与历史任务 |
| 删除或忘记 | `y` 确认，`Esc` / `n` 取消 |
| 刷新、退出 | 每五秒自动刷新，`Ctrl+R` 立即刷新。`q` 退出或逐层按 `Esc` 返回 |

未命名任务优先显示独立工作目录名，其次显示成员或主控工具名以及本地创建时间。旧记录缺少创建时间时使用活动时间。同一个项目内的已关闭任务按显示时间从新到旧排列。遇到同名且时间相同的任务，列表会补一段短 ID，可在项目树内搜索。显示名不会覆盖原记录。完整路径和 ID 在详情中。

`linked` 显示已关联原生对话的窗格数和目标窗格总数。恢复前会重新核对，无法继续的对话会新开。项目树在新标签页恢复任务，行内选择器按命令参数恢复。

宽屏的预览在右侧，窄屏移到下方，空间不足时用 `→` 查看。项目树和工作流在打开时向 Rex 查询一次明暗模式，沿用终端前景色与背景色。无法取得模式时参考 `COLORFGBG`，默认采用深色主题的辅助色。可用 `REX_ADE_THEME=light` 或 `REX_ADE_THEME=dark` 指定辅助色，`NO_COLOR=1` 关闭终端着色。管道与 JSON 输出保留原有格式。

### 工作流侧栏

![Rex 工作流的成员、消息和阻塞状态](assets/workflow.png)

侧栏按单列显示项目和任务、成员、消息、工作流和仓库。成员行保留阻塞和待发状态。单独打开的工作流在宽屏下可并排显示成员和消息，并保留职责和流程说明。点击成员即可聚焦，也可按 `j` / `k` 或方向键选择，再按回车。`Tab` / `Shift+Tab` 在分区间移动，滚轮或翻页键滚动。`m` 打开项目树，`?` 查看操作，`r` 刷新，`q` / `Esc` 退出。配置和状态文件变化会合并刷新，默认每三秒核对一次 Rex。

```sh
rex-ade board --once --no-color
rex-ade board --once --sidebar --width 32 --no-color
rex-ade board --once --json
rex-ade board --interval 5s
rex-ade status --block "$REX_BLOCK" --json
```

`board --json` 连续输出快照，单次读取要带 `--once`。`NO_COLOR=1` 关闭界面着色。

## 团队文件

`rex-ade team path` 打印当前文件。显式 `--file FILE` 优先，其次是指定的 `--scope project` 或 `--scope session`。默认先找已存在的任务文件，再选项目文件。都不存在时目标为项目文件。`start --team FILE` 把该文件绑定到任务。

```sh
rex-ade team member set @coder --harness codex --model default --permission native --role "Implementation"
rex-ade team member set @reviewer --harness codex --permission readonly --readonly --role "Review"
rex-ade team validate
rex-ade team history
rex-ade team undo
```

`team member set` 保留未指定字段，`--readonly=false` 可以清除该字段。`team member rm @coder` 会同步移除相关流程边。`validate` 校验并记录原文快照。`undo` 恢复上一个不同版本。

通过 `start` 打开的任务会复用同名常驻成员。已运行的成员无法通过再次 `spawn` 更换参数。若新指定的模型、权限、推理级别或仓库不一致，命令会提示冲突。

手工编辑也可使用以下格式。

```yaml
---
version: 1
layout:
  mode: sidebar
  max_panes: 3
  board: true
  board_ratio: 16
lead: lead
members:
  lead:
    harness: codex
    model: default
    permission: native
    lifecycle: teammate
    role: Coordinator
  coder:
    harness: codex
    model: default
    permission: native
    lifecycle: teammate
    role: Implementation
  reviewer:
    harness: codex
    model: default
    permission: readonly
    readonly: true
    lifecycle: teammate
    role: Review
workflow:
  - "user -> lead: requirements"
  - "lead -> coder: implement"
  - "coder <-> reviewer: review"
  - "reviewer -> lead: findings"
---
```

文件采用缩进式 YAML 前置配置子集。结束分隔线后可以写 Markdown 协作约定。`workflow` 仅用于展示流程，不会触发指令。`layout.max_panes` 限制成员列并发数，默认 3，范围 1–12，主控和侧栏不占名额。

## 权限与工作目录

- `permission: native` 沿用 CLI 行为。`auto` 和 `full` 使用所选引擎配置的参数。空参数会保留原生行为。手写团队文件省略权限时沿用旧版 `full` 默认值。
- `permission: readonly` 要求配置了对应的只读或计划模式参数。内置 Codex、Claude 和 agy 提供此映射。未配置映射时校验失败。具体限制由 CLI 执行，可能限制消息写入。
- `permission: collaborate` 仅用于标准 Codex 命令，启用工作区写入、网络访问和状态目录访问，关闭审批提示。
- `readonly: true` 是审查职责声明。名为 `reviewer` 的成员沿用审查约定。支持启动上下文的引擎会收到相应提示。仅有角色声明无法限制系统访问。
- 默认使用项目工作目录。主控和其他成员均可用 `repo: backend` 选择多仓库工作区下已识别的直接子仓库。`layout.default_worktree: true` 隔离单仓库任务，`worktree: isolated` 隔离成员。工作树位于 `.worktrees/`，分支以 `ade/` 开头。关闭、归档和删除记录均不会合并或清理 Git 分支。

## 消息和排队

在已登记的成员窗格中运行命令。正文使用单行可打印文本。

```sh
rex-ade spawn @coder
rex-ade send @coder "请实现键盘导航并返回测试结果" --expect-reply
rex-ade say "结果列表的字段已确定" --wait 0
rex-ade chat
rex-ade inbox
```

从受管成员窗格运行 `status`、`history` 和 `inbox` 默认只显示当前任务的成员、结果和待发消息。用 `--all` 查看全局记录。普通终端沿用全局视图。`status --block BLOCK_ID` 可定向查看指定窗格所在的标签页。`status --details` 在终端中展开原始 Rex 状态、任务阶段和窗格 ID。

| 目标程序状态 | 默认行为 |
| --- | --- |
| `idle` / `done` | 在上一次提交已确认后发送 |
| `working` | 默认 Codex、Claude 和 Pi 支持中途输入，其他引擎排队 |
| `blocked` / 未知 | 保留队列，即使传入 `--steer` |

`--queue` 等待空闲，`--steer` 允许在工作中输入。`--wait` 是前台重试预算，默认 90 秒。`--wait 0` 仍尝试一次。群发共享等待预算并逐人报告结果。`--id KEY` 可为 `send` 指定幂等键，重复同一请求返回原记录。

- `submitted` 只说明输入已提交或消息已主动领取。用 `rex-ade reply ID "结果"` 回复。成员可用 `accept`、`progress`、`blocked`、`complete` 和 `fail` 记录工作阶段。
- `queued` 等待重试。`rex-ade flush --block BLOCK_ID` 尝试该收件人的队首。`rex-ade watch 10m --interval 1s` 在前台重试已登记的待发队列。进程退出后停止。
- `uncertain` 表示提交结果不明确。先核对目标窗格，再运行 `rex-ade resolve ID submitted` 或 `rex-ade resolve ID cancelled`。待发消息也可取消。不要盲目重发。
- `receive` 主动领取当前收件人的一条排队消息，`listen` 最多等待两分钟。两者都会消费队首。仅查看队列用 `inbox`。

## 任务恢复

```sh
rex-ade tasks --here --table
rex-ade tasks --all --json
rex-ade task show search
rex-ade resume search --new-tab
rex-ade resume --last --here --keep-shell
rex-ade resume search --fresh --all-panes --no-board
```

`tasks` 在交互式 Rex 终端里优先打开项目树。`--table` 或 `--json` 列出数据。`--status active|closed|archived` 筛选状态。`resume` 默认打开已关闭任务，`--table` 使用行内选择器。`--last` 选当前项目最近关闭的任务，可配合 `--all` 跨项目查找。

显式指定任务时，活动任务直接聚焦。已关闭任务在仅有一个可用启动窗格的标签页原地恢复，其他情况新建标签页。`--here` / `--new-tab` 可指定位置。默认恢复主控和关闭标签页前仍存活的成员，`--all-panes` 包含早前单独关闭的成员。子仓库与保存的工作目录不匹配、工作目录失效、受管工作树被软链接替换或切换到非预期分支时停止恢复，保留现有文件。

Codex 优先使用运行时线程 ID，也可经只读 SQLite 索引和启动标记关联。Claude 和 Pi 检查会话文件。OpenCode 要求目录、创建时间和窗格归属均无歧义。agy 可用已记录的 ID。找不到可靠关联时，该窗格新开对话。`--fresh` 对所有恢复窗格跳过原生会话关联。任务聊天记录按任务 ID 保留。

`task rename` 只更改显示名。`task archive` 归档非活动任务。`task delete` 删除登记，`--force` 可解除活动任务的管理，保留 Rex 窗格。`task close` 只接受完全受管理的项目任务标签页。用 `start` 创建的手动标签页请在 Rex 中关闭。

## 数据位置和卸载

| 位置 | 内容 |
| --- | --- |
| `~/.config/rex-ade/` | `harnesses.toml`、`projects.json`、`SKILL.md` |
| `teams/<项目键>.md` | 项目团队，位于配置目录下 |
| `teams/<项目键>--<任务>.md` | 任务覆盖，位于配置目录下 |
| `teams/.snapshots/` | 版本历史。外部文件按绝对路径区分 |
| `~/.local/state/rex-ade/` | `registry.json`、上下文、会话文件、锁和临时导航请求 |

支持 `XDG_CONFIG_HOME`、`XDG_STATE_HOME` 和优先级更高的 `REX_ADE_CONFIG_DIR`、`REX_ADE_STATE_DIR`。`REX_BIN` 可指定 Rex 可执行文件。项目和任务标准路径沿用原历史键。旧版外部文件仅按文件名保存的快照仍留在原目录，因同名歧义不自动参与新路径的撤销。

先运行 `./install.sh --uninstall --dry-run` 检查范围，再用 `./install.sh --uninstall` 卸载。自定义安装路径需带原 `--prefix`。团队和状态目录保留。检查 Rex 主配置中是否仍有手工添加的加载语句，按需移除并重新加载。
