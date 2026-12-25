---
version: 1
layout:
  mode: sidebar
  max_panes: 3
  default_worktree: false
  board_ratio: 16
lead: architect
members:
  architect:
    harness: codex
    model: gpt-5.3-codex
    reasoning: high
    permission: full
    lifecycle: teammate
    worktree: inherit
    role: 主控架构师与任务调度者
  coder:
    harness: claude
    model: claude-sonnet-4-6
    reasoning: medium
    permission: full
    lifecycle: ephemeral
    worktree: inherit
    role: 功能实现与单元测试
  reviewer:
    harness: codex
    model: gpt-5.3-codex
    reasoning: xhigh
    permission: full
    lifecycle: ephemeral
    worktree: inherit
    readonly: true
    role: 代码评审与并发/边界问题审计
workflow:
  - "user -> architect: requirements & delivery"
  - "architect -> coder: assign & scope"
  - "architect -> reviewer: review criteria"
  - "coder <-> reviewer: discuss & review"
  - "reviewer -> architect: review verdict"
---

# 团队协作协议

## 主控职责（@architect）
- 你是当前项目的唯一人工对接入口。收到需求后先拆解任务，再按专长通过 `rex-ade spawn @<member>` 派发。
- 你可以随时根据项目需求直接修改 `$REX_ADE_TEAM_FILE` 或调用 `rex-ade team member set` 调整模型、推理级别和权限（`full` / `auto` / `readonly`），改完后运行 `rex-ade team validate` 确认本地已安装对应引擎并使配置生效。

## 派活与汇报规范
- 派发子任务使用 `rex-ade send @<member> "<目标、文件范围、验收标准>" --expect-reply`。
- 发送后无需轮询等待，直接结束当前回合；对方进入空闲状态时会自动收到消息，并用 `rex-ade reply <msg_id> "..."` 回传结果。

## 验收门禁
- 合并前必须通过单元测试与静态检查；重要改动必须经过 `@reviewer` 审查。
