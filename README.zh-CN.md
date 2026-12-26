# rex-ade

[English](README.md) · [使用指南](docs/usage.md) · [架构](docs/architecture.md) · [参与贡献](CONTRIBUTING.md) · [安全说明](SECURITY.md) · [MIT](LICENSE)

在一个 [Rex](https://www.superlogical.com/rex/docs) 标签页里组织本地编程 Agent。左侧看工作流，中间和主控对话，右侧按需展开成员。按 `Ctrl+A` 再按 `A`，在 Rex 原生面板里选择项目和任务。

**无 Hook，无常驻服务。** 插件只注册命令和快捷键。发送命令在前台检查收件窗格，退出后不会继续投递。项目树和侧栏只在打开期间刷新。

> [!WARNING]
> 默认 Codex 和 Claude 主控使用 `full`，可能绕过审批或沙箱。请仅在可信项目中使用。`readonly: true` 只表达审查职责，实际启动参数由 `permission` 决定。详见[权限与工作目录](docs/usage.md#权限与工作目录)。

## 从当前仓库安装

需要 Rex、Go 1.27.5 和至少一个支持启动指令的本地 CLI。默认支持 Codex、Claude Code 和 Pi 担任主控。请先完成相应 CLI 的登录。

```sh
./install.sh --from-source --no-path
~/.local/bin/rex-ade doctor
```

本地构建会安装到 `~/.local/bin`，部署 Skill 和 Rex 插件，按需追加加载语句并尝试重新加载 Rex。`--no-path` 保留原有 shell 配置。如果该目录尚未加入 `PATH`，可以去掉此参数，或使用绝对路径。

只构建当前工作区可运行 `make build`。二进制位于 `bin/rex-ade`。已有新版二进制的用户可执行 `rex-ade setup` 更新插件和 Skill。

## 开始一项任务

在 Rex 的空白标签页中进入项目目录。

```sh
rex-ade start --name search
```

首次运行会启动 `@lead` 和 `workflow`。有项目级团队配置时，新任务会复用它。没有配置时，可以直接工作，也可以请主控组建团队。

> 请实现搜索建议。让开发成员负责接口和键盘操作，审查成员检查空结果与并发请求。跑完测试后汇总结果。

默认在新布局通过核验、状态写入成功后关闭启动 shell。要保留它，请加 `--keep-shell`。

| 场景 | 命令 |
| --- | --- |
| 按已有团队直接启动两位成员 | `rex-ade start --name search @api @reviewer` |
| 本次使用指定文件 | `rex-ade start --team ./team.md @api` |
| 调整侧栏或隐藏侧栏 | `rex-ade start --board-ratio 20` 或 `rex-ade start --no-board` |
| 打开项目树 | `rex-ade manage` |
| 查看任务与会话绑定 | `rex-ade tasks --table`、`rex-ade task show search` |
| 恢复任务 | `rex-ade resume search` |
| 在新标签页用新对话恢复 | `rex-ade resume search --new-tab --fresh` |

## Rex 交互

在命令面板搜索 `ADE`，或松开 `Ctrl+A` 后按下表第二键。

| 第二键 | Rex 动作 | 用途 |
| --- | --- | --- |
| `A` | Projects & Tasks | 选项目新建任务，选任务聚焦、恢复、重命名或定位到项目树 |
| `K` | Quick Switch | 一步切换成员、项目或任务 |
| `R` | Resume Task | 搜索并恢复已关闭的任务 |
| `S` | Team Status | 查看当前标签页的成员状态，选择成员聚焦 |
| `L` | Open Task Explorer | 打开可折叠的项目树和窗格预览 |
| `W` | Workflow | 在新标签页查看当前工作流 |
| `P` | Open Current Project | 打开当前项目会话 |
| `E` | Edit Team | 编辑当前团队文件 |

**项目 → 任务**始终在同一列表里。原生面板优先列出当前目录，取消不会执行动作。选 `Show in Task Explorer` 可在浮层中定位同一行。没有可用的原生面板时，项目和任务操作会打开浮层，成员状态会在标签页中显示。

![Rex 项目树和任务恢复布局](docs/assets/manager.png)

在项目树中，选中已登记的项目后按 `n` 新建任务。点三角或按 `Space` 折叠项目，`z` 切换全部，`/` 搜索，`s` 筛选。`→` 进入任务或查看详情，`←` 返回，`?` 显示当前行可用的操作。回车或双击执行默认动作。工作流侧栏中可以点击成员，或用 `j` / `k` 选择后按回车聚焦。按 `m` 打开项目树。

活动任务直接聚焦。恢复已关闭的任务时，新标签页会打开主控和上次仍在使用的成员。已有的原生对话只有在能可靠匹配时才会继续，其他窗格新开对话。

## 团队和消息

```sh
rex-ade team path
rex-ade team member set @api --harness codex --model default --permission native --role "API"
rex-ade team validate
rex-ade spawn @api
rex-ade send @api "检查搜索 API 的空结果处理并报告测试结果" --expect-reply
rex-ade chat
```

默认团队文件保存在 `~/.config/rex-ade/teams/`。`--scope session` 可为当前任务创建独立配置。消息和会话绑定按任务区分。默认共享项目文件，涉及并行写入时可使用 Git worktree。

在受管成员窗格里，`status`、`history`、`inbox` 默认只显示当前任务，可用 `--all` 查看全局记录。普通终端沿用全局视图。

`send`、`reply` 和 `say` 默认在前台最多重试约 90 秒。`--wait 0` 只尝试一次。`queued` 表示还在队列中，`submitted` 表示终端已提交输入。可显式运行 `rex-ade watch 10m` 处理待投递消息。遇到 `uncertain` 时先查看收件窗格，再[核对投递结果](docs/usage.md#消息和排队)。

更多安装方式、配置示例和升级注意事项见[使用指南](docs/usage.md)。开发和隔离验证见[参与贡献](CONTRIBUTING.md)。
