# 协作架构

[返回中文首页](../README.zh-CN.md) · [使用指南](usage.md) · [源码入口](../cmd/rex-ade/main.go)

```mermaid
sequenceDiagram
    participant User as 用户
    participant Lead as 协调者
    participant Coder as 开发成员
    participant Review as 审查成员
    User->>Lead: 描述需求
    Lead->>Coder: 邀请并分工
    Lead->>Review: 约定验收范围
    Coder->>Lead: 报告进度
    Coder->>Review: 讨论边界并请求复核
    Review->>Coder: 反馈意见
    Review->>Lead: 提交审查结论
    Lead->>User: 验证并汇总
    User->>Lead: 追加需求
    Lead->>Coder: 在原窗格继续
```

## 身份与生命周期

手动创建的窗口是协作边界。调度器以会话、窗口和 Block ID 标识已登记成员。团队配置采用项目级默认（`~/.config/rex-ade/teams/<project>.md`）与会话/任务级覆盖（`~/.config/rex-ade/teams/<project>--<task>.md`）两层结构，由 `internal/team/resolve.go` 统一按「显式文件 > 会话级存在 > 项目级存在 > 项目级默认目标」解析，并向窗格导出 `REX_ADE_TEAM_FILE`、`REX_ADE_PROJECT_TEAM_FILE`、`REX_ADE_TASK_TEAM_FILE` 和 `REX_ADE_TEAM_SCOPE`。`Task.TeamFile` 仅记录会话级绑定路径（或 `--team` 显式路径），避免覆盖项目级语义。`rex-ade start` 会在项目级 `team.md` 存在时直接加载团队（不存在时以空白群聊启动默认主控 `@lead`），先在锚点左侧拆分主控，再在主控左侧按 `board_ratio`（默认 `16`）拆分窄宽度的 `workflow` 侧边栏运行 `rex-ade board`（动态解析并监听项目级与会话级变化，仅在显式 `--team` 时透传 `--team-file`；不计入 `max_panes`，不加入消息成员表），最后默认关闭原启动终端（`--keep-shell` 可将其留在最右侧）并通过 `session.resize_pane` 维持比例。后续拉起的成员窗格显式锚定在主控右侧或上一个成员窗格下方，形成 `[ workflow | 主控 | 成员列 ]`。别名供人和 Agent 寻址。协调者负责分工，各成员都可直接发送消息。任务完成和程序空闲分别记录，完成一轮不会清空长驻成员的上下文。

项目/任务管理面板通过 Rex 的 `session.new_layer` 在当前窗口创建居中的 `floating` 层（`kind: floating`，bounds `0.08/0.06/0.84/0.88`，块标签 `ade-manager`），运行 `rex-ade manage --inside`；再次打开时在 `session.view` 中查找并复用、`raise_layer` + `focus_block` 聚焦已有浮层（已最小化的浮层用 `set_layer_state` 恢复并聚焦）。TUI（`internal/tui`）提供 Tasks / Projects 两个页签与鼠标点击/双击/滚轮交互：重命名、归档、删除、恢复任务，以及打开项目 Session 或从 `projects.json` 移除项目记录。从浮层恢复任务固定使用 `--new-tab`，避免改动浮层所在窗口的布局。Rex Lua 动作使用 `rex.exec.start(argv, { detach = true })` 启动后台命令，否则动作返回后子进程会被回收，快捷键/命令面板将没有实际效果；`lua/actions.lua` 显式解析 `rex-ade` / `rex` 的绝对路径并把触发点 `ctx.session_id` 与 `ctx.block_id` 透传给 CLI，用 `block inspect`（`GetBlock`）与 `block call process` 解析窗口、会话与工作目录。

## 消息路径

发送端先写本地快照，再检查目标身份、程序状态与引擎 `steer` 能力。`idle`/`done` 时直接投递；支持 steer 的引擎（默认 `codex`、`claude`、`pi`）在 `working` 时默认直接 **steer** 注入终端实现及时纠偏；`blocked`（审批/交互提示）或显式 `--queue` 时按收件人排队等待事件唤醒。文本通过 Rex `block.event` 的 `paste` 事件（bracketed paste）投递，再发送 Enter 提交，避免长消息触发终端 TUI 的 paste-burst 吞掉回车；旧版 Rex 回退到 `rex send`。发送成功只说明输入已提交，业务完成需要成员反馈。异常中断可能产生不确定状态。

## 代码导航

| 路径 | 职责 |
| --- | --- |
| [assets.go](../assets.go) | 内嵌 Lua 插件、状态钩子与动态团队 Skill |
| [cmd/rex-ade](../cmd/rex-ade) | 参数、`setup`、`board`、状态和生命周期命令 |
| [internal/board](../internal/board) | 仓库/成员/协作流程快照采集、窄宽度 CJK 渲染与实时监听 |
| [internal/layout](../internal/layout) | 团队启动、左侧流程面板与成员窗格锚定、任务对账/布局恢复、Worktree |
| [internal/session](../internal/session) | 各 Agent CLI 会话 ID 预分配、`CODEX_THREAD_ID` 自动绑定、SQLite 索引按需查询与恢复校验 |
| [internal/rex](../internal/rex) | Rex CLI 适配（含 `-b`/`--ratio`、`FocusWindow` 与兼容回退）与模拟客户端 |
| [internal/mailbox](../internal/mailbox) | 私聊、广播、跨恢复历史聊天保留与投递 |
| [internal/state](../internal/state) | 文件锁、一等公民 `Task` 快照与原子写入 |
| [internal/config](../internal/config) 与 [internal/team](../internal/team) | 路径、CLI 参数、`workflow` 规范解析与团队校验 |
| [lua](../lua) 与 [skill](../skill) | Rex 动作、事件和协作指令 |
