# 参与贡献

先阅读[架构](docs/architecture.md)和[使用指南](docs/usage.md)。欢迎提交可复现的问题、测试和改进。

## 本地验证

准备 Go 1.27.5、Git、Make、Lua 5.1 或 LuaJIT、jq 和 ShellCheck。Go 测试使用临时目录、模拟 Rex 和本地 Git 仓库，无需启动桌面应用或登录代理 CLI。

```sh
make check
make build
shellcheck install.sh scripts/*.sh
make install-smoke
```

`make check` 和 CI 使用同一套检查，覆盖 Lua 动作、Go 格式、依赖一致性、`go vet` 和 Go 竞态测试。`make install-smoke` 在临时 HOME 下检查源码安装、重复升级、配置保留、文档中的团队示例和卸载。它用临时命令模拟 Rex 配置重载和发布包下载，并验证校验失败后原二进制保持不变。

安装了 Rex CLI 时，还可执行以下集成测试。

```sh
REX_BIN="$(command -v rex)" make rex-smoke
```

脚本启动独立的本地 Rex 服务，通过专用 Unix socket 连接。它使用临时配置和能发出程序状态的回显程序，验证分屏、键鼠聚焦、消息提交与重试、无客户端时的回退、任务恢复和关闭。退出时清理该服务及其目录。原生弹窗交互和真实代理的启动参数仍需在适合的桌面环境中验证。

## 改动约定

- 保持显式操作。插件加载只注册动作与快捷键。队列在发送命令或显式前台命令运行期间处理。
- 新建、恢复和加入成员共用启动参数编译器。所有模板以参数数组传递。变更引擎默认值时同步 `templates/harnesses.toml`。
- 修改状态时覆盖旧数据迁移、失败回滚和并发操作。测试同一角色在不同标签页内互不干扰，失败后保留已有用户窗格。
- 修改界面时参照[界面设计](docs/design.md)检查项目折叠、窄屏、中文与组合字形、无颜色、调整尺寸、搜索和取消。点击范围与实际可见内容保持一致。
- 修改 CLI 时同步帮助、文档、[Skill](skill/SKILL.md) 和相应示例测试。提交时说明实际验证的环境和未覆盖部分。

报告敏感问题请使用[安全报告流程](SECURITY.md)。
