# 参与贡献

欢迎提交可复现的问题、文档修订和小范围改进。先阅读[协作架构](docs/architecture.md)了解模块职责。

## 本地开发

安装 Go、Make 和 Lua 5.1。Go 单元测试使用模拟客户端，无需运行 Rex 或登录 Agent。

```sh
go mod verify
go test -race ./...
go vet ./...
make build
make lua-check
lua5.1 scripts/test-hook.lua
```

## 提交前检查

- 用 `gofmt` 格式化改动。修复问题时尽量添加能复现原行为的测试。
- 变更 CLI 参数时同步更新帮助、示例和 [Skill](skill/SKILL.md)。
- 改动消息或窗格逻辑时，在空白测试项目打开两个标签页，确认同名成员互不干扰，普通窗格保持原样，第二轮任务复用原成员。
- 在 PR 中注明测试环境、执行过的检查和没有验证的部分。避免上传终端原始记录或个人配置。

请使用[安全报告流程](SECURITY.md)处理敏感问题。
