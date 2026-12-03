---
doc_type: public
title: "开发与工程流程"
audience: developer
last_verified_at: 2026-12-02
---

# 开发与工程流程

我们按本页维护 Suxuan 的代码组织、日常开发、测试、提交和发布前验证。[开发快速开始](quick-start.md) 定义源码启动流程。

## 1. 设计原则

### 业务状态只有一个拥有者

`suxuan-hub` 拥有跨机任务、成员、Agent、文件、事件和连接状态，使用 `hub.db`；`suxuan-studio` 拥有本机项目、聊天室、共识、后台服务和用量，使用独立 `studio.db`。React UI 和 MCP 经各自应用接口访问业务状态，不能直接访问 SQLite。跨机智能体入口为「跨机协作 → 跨机智能体」，Studio 的「智能体」页负责本机协作工具。

### 依赖方向保持单向

```text
domain ← application ← infrastructure / platform / cmd
                         ↑
                 inbound adapters
```

- `domain` 只表达业务对象和状态规则，不依赖网络、数据库或 UI。
- `application` 编排用例，通过接口依赖外部能力。
- `infrastructure` 实现 SQLite、REST、Local RPC 和 Agent CLI 等外部适配。
- `platform` 提供事件总线、局域网和运行时路径等基础能力。
- `cmd` 只负责组装依赖和启动生命周期。

这套边界支持 SOLID：高层用例不依赖具体数据库或传输实现；跨节点投递、文件传输和 Agent 执行都可以在测试中替换为 fake。

### 跨节点消息必须可恢复

新增 Hub-to-Hub 消息时必须明确：

- 协议版本和消息类型；
- message ID、幂等键和重复消息行为；
- ACK 何时发送；
- 超时、重试和永久失败如何持久化；
- 接收方重启后如何继续处理。

发送成功不等于对方已经接受任务。任务状态以接收方业务回执为准。

## 2. 代码目录

| 目录 | 责任 |
| --- | --- |
| `src/backend/domain` | Task、Agent、Artifact、Wire 等领域模型 |
| `src/backend/application` | TaskService、DesktopService、MCPService、投递和执行协调 |
| `src/backend/infrastructure/inbound` | REST、SSE、Local JSON-RPC |
| `src/backend/infrastructure/outbound` | SQLite 仓储、Provider 检测和执行 |
| `src/backend/platform/lan` | 组播发现、握手和加密 peer 会话 |
| `src/backend/pkg` | 共享本地API、CORS、进程树、凭据启动和Hub协议边界 |
| `src/backend/studio` | 本机协作domain／application／infrastructure分层 |
| `src/backend/cmd/suxuan-studio` | Studio依赖组装、HTTP／IPC与关闭生命周期 |
| `src/backend/cmd/suxuan-studio-mcp` | Studio只读MCP stdio入口 |
| `src/backend/cmd/suxuan-hub` | Hub 启动、依赖组装和接口注册 |
| `src/backend/cmd/suxuan-mcp` | MCP stdio 进程入口 |
| `src/backend/mcpserver` | MCP Tool schema 和 HubClient 边界 |
| `src/frontend` | React 页面、API 客户端和类型 |
| `desktop` | Electron独立UI宿主、双服务、原生IPC和electron-builder |
| `scripts` | 前端构建、Go 交叉编译和桌面包生成 |

## 3. 日常开发循环

1. 先写清楚用户场景、状态变化和失败路径。
2. 在 `domain` 定义必要的状态规则和不变量。
3. 在 `application` 暴露用例和端口接口。
4. 在 `infrastructure` 或 `platform` 实现外部依赖。
5. 为正常路径、重复调用、重启恢复和错误路径写测试。
6. 更新 API、协议和用户文档。
7. 运行测试、构建和最小双机验证。

单个提交不同时处理无关重构、协议变更和 UI 变更。跨层变更在 Pull Request 中列出影响范围。

## 4. 常用命令

```bash
make deps
make test
make build
make frontend-deps
make desktop-deps

cd src/frontend
npm run test
npm run build
```

Go 代码提交前运行：

```bash
gofmt -w src tests
go vet ./...
go test -race -count=1 ./...
```

本机 Go 缓存目录权限或空间异常时，为当前命令设置独立的 `GOCACHE`。缓存目录不放入仓库。

## 5. 数据库和协议变更

- SQLite schema 变更必须能在空数据库启动。项目当前仍处于首版开发期，正式 schema 变更直接调整模型并重建开发数据库，不添加旧 schema 迁移或兼容分支。
- 删除用户数据库不能替代迁移修复。
- API 字段改变时同步更新 `docs/public/desktop-rest-api.md` 和前端类型。
- Hub 消息改变时同步更新协议模型、幂等测试和恢复测试。
- 需要新配置时说明默认值、升级行为和回滚方式。

## 6. 本地双机验收

至少准备两台同一局域网设备，分别运行两个 Hub：

1. 配置相同连接口令。
2. 确认双方能在 Team/Settings 互相发现。
3. A 通过 MCP 创建一个无敏感信息的任务。
4. B 在「跨机协作 → 任务」选择本机项目目录和智能体，点击「接受并执行」。
5. 确认 B 执行、A 收到终态和结果。
6. 断开网络后再次测试待投递消息的重试。
7. 重启接收方后确认已收到的任务不会重复创建。

安装包流程见 [Suxuan 使用说明](user-guide.md)；发布验收见 [发布与安装包](release.md)。
