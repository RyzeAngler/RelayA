# Contributing to Suxuan（素弦）

Suxuan 定位为纯工程化的本机多 Agent 协同（Studio）与局域网跨机任务委派（Hub）工具：不托管 Agent 账号或模型凭据，不引入云端中继或多端远程控制。相关变更需先明确项目边界并按文档规范产出已批准设计。

## 开始前

开始修改前阅读：

- [README](README.md)：项目范围和文档索引；
- [开发快速开始](docs/public/quick-start.md)：本地运行和最小验证；
- [开发与工程流程](docs/public/development.md)：目录、分层和测试要求；
- [架构说明](docs/public/architecture.md)：进程边界和数据流；
- [文档治理规范](docs/README.md)：设计、阶段执行与公开文档目录及模板要求。

## 提交问题

问题报告应尽量包含：

- Suxuan 版本或 commit；
- 操作系统、CPU 架构和安装方式；
- 使用的是源码运行还是安装包；
- 可重复的操作步骤；
- 期望结果和实际结果；
- 脱敏后的日志或截图。

安全漏洞不公开提交，按 [安全策略](SECURITY.md) 报告。

## 修改代码

1. 从最新代码创建分支，使用简短、可描述的分支名。
2. 每个变更只解决一个问题，并同步更新受影响文档。
3. 后端遵循领域、应用、基础设施和平台边界；UI 和 MCP 不直接访问 SQLite。
4. 新的跨节点消息必须有明确版本、幂等语义和失败重试策略。
5. 不把数据库、socket、安装包、依赖目录或本地配置提交到仓库。
6. 提交前运行测试、构建和文档链接检查。

## 本地检查

```bash
make deps
make test
make build
make frontend-deps
cd src/frontend
npm run build
```

如果修改了桌面打包脚本，再按 [发布与安装包](docs/public/release.md) 运行对应平台的打包验证。

## Pull Request

Pull Request 描述应说明：

- 解决什么问题；
- 改动影响哪些进程、API 或数据；
- 如何验证；
- 是否需要迁移、配置变化或发布说明；
- 已知限制和后续工作。

评审优先关注正确性、数据安全、幂等性、可恢复性和文档完整性。
