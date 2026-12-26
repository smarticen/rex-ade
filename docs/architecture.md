# 架构与运行边界

[首页](../README.zh-CN.md) · [使用指南](usage.md) · [验证方法](../CONTRIBUTING.md)

一次操作由用户调用的命令、快捷键或已打开的界面发起。Rex 持有会话、窗口、浮层和终端。rex-ade 保存项目映射、任务快照、成员绑定和消息记录。代理 CLI 自己保存原生对话。

```mermaid
flowchart TD
    A["Rex 动作 / 快捷键"] --> U["Rex 原生选择器与输入框"]
    A --> C["cmd/rex-ade"]
    U --> C
    C --> M["项目树 · internal/tui"]
    C --> B["侧栏 · internal/board"]
    C --> V["分组、命名、状态 · internal/display"]
    M --> V
    B --> V
    V --> T["internal/terminal"]
    M --> T
    B --> T
    C --> L["启动、恢复、关闭 · internal/layout"]
    C --> Q["消息 · internal/mailbox"]
    L --> H["团队与引擎 · internal/team + config"]
    L --> S["对话关联 · internal/session"]
    L --> R["internal/rex"]
    B --> R
    Q --> R
    R --> X["Rex CLI / Server"]
    L --> D["internal/state"]
    B --> D
    Q --> D
```

## 身份与状态

| 对象 | 标识 | 规则 |
| --- | --- | --- |
| 项目 | 规范化根目录、项目键 | 允许目录重名。项目键冲突时拒绝覆盖。忘记项目仅移除登记 |
| 任务 | 稳定的 `Task.ID` | 名称可以更改。界面提交精确 ID，删除后保留历史引用的 ID |
| 当前布局 | Rex session、window、block | 窗格移动或改名后重新核验，标签本身不能证明归属 |
| 成员 | 任务 ID、别名、窗格 ID、启动标记 | 同一别名重启时沿用排序，每次新对话使用新标记 |
| 原生对话 | CLI 会话 ID 或文件 | 已分配的 ID 预留，自动发现遇到歧义时放弃 |
| 消息 | 消息 ID、收件窗格、任务 ID | 同一收件人按队列顺序提交。旧窗格的待发消息不会转投同名新成员 |

[状态仓库](../internal/state/store.go) 用 `Snapshot` 读取最近一次提交的 JSON。只读快照不能保存。写操作获取文件锁、重新读取并校验，通过同目录临时文件替换结果。读者看不到半个文件。项目登记、团队历史、布局变更、会话创建、浮层创建和每个收件人的提交各有独立操作锁。

[旧版迁移](../internal/state/migration.go) 优先使用已保存的 pane 和父子绑定，再匹配项目、会话、窗口和旧任务名。无可靠归属的记录保留。`inactive` 归为已关闭。迁移先在内存中完成，正常写事务或显式对账再持久化。

[状态和消息查询](../cmd/rex-ade/activity.go) 在受管成员窗格中按任务筛选。实时状态只查询同一标签页的现有成员。历史结果和待发记录可以凭稳定的任务 ID 跨越恢复操作。没有可靠 ID 的旧记录只在原标签页内匹配。普通终端和显式 `--all` 查询保留全局视图。

## 布局事务

1. [来源解析](../cmd/rex-ade/origin.go) 核对触发操作的窗格、会话和窗口，优先采用活动任务的项目根。新开的编辑器或浮层不代表原标签页。
2. [启动](../internal/layout/start.go) 和[恢复](../internal/layout/resume.go) 生成同一种[计划](../internal/layout/plan.go)。团队、引擎、工作目录、权限、命令和布局参数在拆分前确定。每个新上下文使用独立文件。
3. [创建事务](../internal/layout/launch.go) 只跟踪本次新增的窗格。成功取得最后一次完整列表后再登记成员和快照。恢复提交前检查对话是否已被其他窗格占用，并合并未参与恢复的窗格在此期间新发现的关联。失败时逆序清理仍能证明归属的新增窗格，保留用户窗格、已有上下文和 Git 工作树。
4. 成员登记完成后才调整比例、均分成员列和处理启动 shell。关闭前重新核验启动窗格。聚焦失败单独报告，不重新创建已成功的任务。
5. [动态加入](../internal/layout/members.go) 在提交前再次确认主控仍然存在。普通手动任务复用同名常驻成员。可回收成员要同时满足临时角色、已交付、无待处理输入和 Rex 空闲条件。
6. [关闭](../internal/layout/close.go) 只处理由项目任务命令管理的标签页。最终检查和关闭在同一写锁下进行，避免新消息在检查后入队。手动标签页、陌生窗格和仍有待处理输入的布局拒绝关闭。

[对账](../internal/layout/reconcile.go) 每轮按活动会话合并窗口查询。探测时不持有注册表写锁。缺失或矛盾的响应视为探测失败，保留缓存。完整列表确认部分成员消失时单独标记关闭。最后一个成员消失时保留上次可恢复的成员集。写回前通过 [SameLayout / ObserveTab](../internal/state/lifecycle.go) 排除旧观察结果。

## 无 Hook 的投递

插件不订阅全局状态事件。运行中的发送命令按需读取 [Rex 程序状态](https://www.superlogical.com/rex/docs/build/program-status)。前台 `watch` 只检查有待发队首的已管理收件人。前台 `listen` 等待本地注册表变更并领取消息。命令退出后没有后台重试器。

```mermaid
stateDiagram-v2
    [*] --> queued
    queued --> queued: 暂不可投递或等待预算耗尽
    queued --> uncertain: 取得收件人锁并持久化提交标记
    uncertain --> submitted: 粘贴和回车均成功
    uncertain --> submitted: 人工确认已提交
    uncertain --> cancelled: 人工取消
    queued --> cancelled: 人工取消
    queued --> submitted: receive 或 listen 主动领取
```

[投递器](../internal/mailbox/delivery.go) 核对成员、任务、窗格和队首。`idle` / `done` 允许提交，`working` 依赖引擎能力或显式选择，`blocked` / 未知状态保留队列。上一次空闲提交后，需要新的程序状态或显式确认才能继续。

[输入适配器](../internal/rex/input.go) 用 `block.event` 发送粘贴，再发 Enter。仅明确不支持该接口时回退到 `rex send`。回车前采样时间，以识别立即返回的 `done`。投递期间不持有全局写锁。网络或进程中断导致的 `uncertain` 阻塞后续消息，必须查验后处理。该机制避免盲目重试，无法保证端到端恰好执行一次。

## 界面

[项目分组](../internal/display/projects.go)按规范化根目录归并记录。只有项目键的旧数据在目录唯一时归入该目录。没有登记的历史目录只提供分组，无法通过它打开或忘记项目。组内维持任务顺序，项目排序取首个任务的位置，空项目在后。同名目录逐级补上能区分它们的父目录。

[项目树](../internal/tui/manager_tree.go)为管理器和行内选择器维护同一份选区、滚动位置与折叠状态。搜索临时展开匹配分支。刷新按项目键与目录或精确任务 ID 恢复选择。已折叠的任务参与统计，不占用行或鼠标目标。命令行表格和原生选择器复用分组与[显示名称](../internal/display/names.go)。

[任务预览](../internal/tui/manager_preview.go)与[实际恢复](../internal/layout/resume.go)通过 `TaskLayout.Restored` 和 `ResumablePanes` 解析窗格与比例。已关闭的任务仅在能确定分区且空间足够时显示可点击的窗格图。活动标签页允许用户手动调整，预览只列成员。交互规范和测试场景见[界面设计](design.md)。

- [Lua 动作](../lua/actions.lua) 只注册显式动作和快捷键。[原生交互](../lua/switcher.lua) 使用 [Rex Custom UI](https://www.superlogical.com/rex/docs/customize/custom-ui) 的 `pick` 和 `input`。Lua 只接受刚显示过的 ID。Go 生成[选择项](../cmd/rex-ade/palette_items.go)，按项目和任务重建[操作列表](../cmd/rex-ade/palette_actions.go)，执行前重新校验来源和目标。取消不执行动作，执行失败不自动重放。
- Rex for Mac 收起原生面板时会短暂恢复原窗格的输入焦点。对需要切换焦点的确认操作，Lua 在本次动作中调用一次 `/bin/sleep 0.18`，随后再校验、执行。重命名、取消和直接打开浮层都跳过这一步。
- 首次从普通终端打开时，当前目录可作为临时候选。只有用户确认打开或创建才登记目录，历史任务提供的目录没有这项权限。原生列表限制条数和编码大小，末行保留项目树入口。
- [浮层](../cmd/rex-ade/panel.go) 在指定窗口创建或复用 `ADE · Task Explorer`。最小化时先恢复。再次调用定向快捷键时，按浮层 block ID 写一次性导航请求。`Reveal` 携带完整的项目键或任务 ID，定位任务时只展开目标分支。
- [管理器](../internal/tui/manager_run.go) 串行处理键鼠与刷新结果。后台只允许一轮读取。每五秒或手动刷新时获取轻量快照。菜单、编辑与确认期间保持操作目标不变，旧结果不能覆盖本地修改或新的定位请求。执行聚焦或恢复前再次核对选择时的任务状态。
- [侧栏](../internal/board/watch.go) 只在运行期间观察本地注册表与候选团队文件，合并连续写入并定时核对 Rex。点击成员前重新检查身份。原生列表、侧栏和终端共用[成员状态](../internal/display/activity.go)的显示优先级。投递始终独立核验真实状态。
- [共享终端层](../internal/terminal) 负责原始模式、恢复、鼠标、粘贴、缩放、字形宽度和增量绘制。命中区域来自当前帧裁剪后的实际单元格。交互模式启动时向 Rex 查询一次明暗模式，输入解析器单独消费响应。纯文本、管道和 JSON 输出不接管键盘。

## 配置与会话

[团队解析器](../internal/team/resolve.go) 按显式文件、指定作用域、现有任务覆盖、项目默认值的顺序选择文档。[文档模型](../internal/team/document.go) 保留注释、扩展字段和 Markdown 正文。[已有文件写入](../internal/atomicfile/file.go) 保留权限与符号链接，校验只记录原文快照。

[引擎配置](../internal/config/harness_defaults.go) 集中定义六种 CLI。新建和恢复共享[参数编译器](../internal/config/harness_command.go)，先解析模板再逐参数代入值。运行时不通过 shell 解释用户文本。

[会话扫描](../internal/session/scan.go) 在单次对账或恢复中复用索引。Codex 优先绑定匹配的运行时线程，必要时按工作目录只读查询索引并核对启动标记。Claude 和 Pi 预分配会话 ID 或文件。OpenCode 核对创建时间、目录和潜在归属窗格。管理器定时刷新不扫描代理的对话存储。
