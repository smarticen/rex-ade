# 协作架构

[使用指南](usage.md) · [源码入口](../cmd/rex-ade/main.go)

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

手动创建的窗口是协作边界。调度器以会话、窗口和 Block ID 标识已登记成员。别名供人和 Agent 寻址。协调者负责分工，各成员都可直接发送消息。任务完成和程序空闲分别记录，完成一轮不会清空长驻成员的上下文。

## 消息路径

发送端先写本地快照，再检查目标身份和程序状态。可投递时通过 Rex 提交终端输入。忙时按收件人排队。发送成功只说明输入已提交，业务完成需要成员反馈。旧版 Rex 的文本与回车分两步发送。异常中断可能产生不确定状态。

## 代码导航

| 路径 | 职责 |
| --- | --- |
| [cmd/rex-ade](../cmd/rex-ade) | 参数、状态和生命周期命令 |
| [internal/layout](../internal/layout) | 团队启动、窗格复用与 Worktree |
| [internal/rex](../internal/rex) | Rex CLI 适配与模拟客户端 |
| [internal/mailbox](../internal/mailbox) | 私聊、广播和投递 |
| [internal/state](../internal/state) | 文件锁和原子快照 |
| [internal/config](../internal/config) 与 [internal/team](../internal/team) | 路径、CLI 参数、团队校验 |
| [lua](../lua) 与 [skill](../skill) | Rex 动作、事件和协作指令 |
