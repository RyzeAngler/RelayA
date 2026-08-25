# RelayA

我们将 RelayA 定义为运行在每台电脑上的点对点 Agent 任务协作工具。本机 Codex 或 Claude 通过 MCP 把任务交给另一台安装了 RelayA 的电脑；接收方在 Desktop 中接受任务，选择本机 Agent 执行，结果回传给任务发起方。

我们当前只支持一项核心能力：**两台电脑之间的单人到单人任务转交**。多人讨论、Group 任务、云端调度和账户体系暂不提供。

> 当前版本为早期版本，安装包、协议和数据结构可能变化。正式使用前置条件：完成两台电脑的低风险任务测试。

## RelayA 能力

- 在两台同一局域网电脑之间用共享口令互相发现。
- 让 Codex 或 Claude 通过 MCP 发起任务、查看任务和等待结果。
- 在接收方 Desktop 的 Inbox 中接受或拒绝任务。
- 由接收方选择本机 Codex 或 Claude 执行任务。
- 传输可选的任务输入文件，并通过 SHA-256 校验文件完整性。
- 在网络暂时不可用时将待发送消息保存在本地，恢复后自动重试。

任务数据默认保存在本机用户目录，不上传 RelayA 云服务。局域网通道使用共享口令完成握手并加密传输；共享口令本身不会广播。

## 首次配置流程

安装包运行时不依赖 Go、Node.js、npm 或源码。两台电脑分别安装 RelayA，并完成以下配置：

1. 在两台电脑分别安装并启动 RelayA。
2. 打开 `Settings → 局域网连接`，设置同一个共享口令。
3. 等待 `Settings` 或 `Team` 页面显示对方在线。
4. 在两台电脑上安装并登录 Codex 或 Claude，在 `Agents` 页面点击“重新检测”。
5. 把安装包中的 `relay-mcp` 加入发起任务的 Codex 或 Claude。
6. 让发起方 Agent 使用 `team_members` 找到目标成员，再调用 `team_delegate` 创建任务。
7. 接收方在 `Inbox` 接受任务并选择 Codex 或 Claude。
8. 发起方使用 `team_task_wait` 等待结果。

详细操作步骤见 [RelayA 使用说明](docs/user-guide.md)。MCP 配置命令和工具说明见 [MCP 使用指南](docs/mcp.md)。

## 安装包

当前发布流程生成：

| 平台 | 安装包 | 支持架构 |
| --- | --- | --- |
| macOS | `.dmg` | Apple Silicon `arm64`、Intel `x64` |
| Windows | NSIS `.exe` | `x64` |

当前没有 Linux 桌面安装包；Linux 可用于源码开发和运行 Go 服务。

安装包包含 Desktop、`relay-hub`、`relay-mcp` 和前端资源。运行时不依赖 Go、Node.js、npm 或 Python。下载、安装、MCP 配置和升级说明见 [发布与安装包](docs/release.md)。

## 工作方式

```text
Codex / Claude
      │ MCP stdio
      ▼
relay-mcp（无状态协议进程）
      │ 本机 Unix Socket / Local JSON-RPC
      ▼
relay-hub（Go，本机业务状态唯一拥有者）
      ├── SQLite
      ├── Desktop REST API + SSE
      ├── Codex / Claude 本地执行队列
      └── 局域网发现 + 加密 Hub-to-Hub 通道
                              │
                              ▼
                    另一台 RelayA 的 relay-hub
                              │
                              ▼
                    接收方 Desktop → 本机 Agent
```

MCP 使用 `stdio`，不是 HTTP。`relay-mcp` 只负责把 MCP Tool 调用转为本机 Local JSON-RPC；它不直接访问 SQLite、局域网或 Agent 进程。

## 当前范围

已实现的主链路是：

```text
MCP 发起任务
  → 本机保存任务和发送队列
  → 局域网加密投递、ACK、重试
  → 对方 Inbox 出现任务
  → 对方接受并选择 Codex/Claude
  → 本机执行
  → 状态和结果回传
```

当前明确不包含：

- 多人讨论、Group 任务、群组广播。
- 云端中继、账户登录、组织级权限管理。
- Linux/macOS/Windows 的代码签名、公证和自动更新服务。
- Desktop 中直接创建任务；任务由 MCP 发起。

## 文档导航

| 文档 | 使用范围 | 内容 |
| --- | --- | --- |
| [RelayA 使用说明](docs/user-guide.md) | 安装包使用 | 安装、配置、双机任务流程 |
| [故障排查](docs/troubleshooting.md) | 运行维护 | 启动、发现、MCP、Agent、任务问题 |
| [MCP 使用指南](docs/mcp.md) | MCP 集成 | MCP 安装、配置、工具和调用示例 |
| [开发快速开始](docs/quick-start.md) | 源码运行 | 本地启动、测试和最小联调 |
| [开发与工程流程](docs/development.md) | 代码维护 | 代码结构、测试、提交和开发约束 |
| [发布与安装包](docs/release.md) | 发布维护 | 构建 DMG/EXE、CI、签名和发布检查 |
| [架构说明](docs/architecture.md) | 开发者 | 进程边界、数据流和协议边界 |
| [Desktop REST API](docs/desktop-rest-api.md) | API 集成者 | 本机 REST/SSE 接口合同 |
| [贡献指南](CONTRIBUTING.md) | 项目贡献 | 问题报告、代码提交和验证 |
| [安全策略](SECURITY.md) | 安全维护 | 安全边界、漏洞报告方式 |

## 仓库结构

```text
RelayA/
├── src/backend/cmd/relay-hub/       # 本机 Hub 入口
├── src/backend/cmd/relay-mcp/       # MCP stdio 入口
├── src/backend/mcpserver/           # MCP Tool 注册
├── src/backend/domain/              # 领域模型和状态转换
├── src/backend/application/         # 用例、任务投递、执行协调
├── src/backend/infrastructure/      # REST、Local RPC、SQLite、Provider
├── src/backend/platform/             # 事件总线、局域网、运行时路径
├── src/frontend/                    # React Desktop UI
├── desktop/                         # Electron 壳和 electron-builder 配置
├── scripts/                         # 桌面包构建脚本
├── tests/                           # 后端测试
├── docs/                            # 使用、开发、发布和 API 文档
├── Makefile                         # 常用开发命令
└── .github/workflows/               # CI 发布工作流
```

## 开发入口

最小开发命令：

```bash
make deps
make test
make build
make frontend-deps
cd src/frontend && npm run build
```

完整流程见 [开发与工程流程](docs/development.md)。代码提交规范见 [贡献指南](CONTRIBUTING.md)。

## 许可证

本项目使用 [PolyForm Noncommercial License 1.0.0](https://polyformproject.org/licenses/noncommercial/1.0.0/)。它允许在非商业目的下使用、修改和再分发，但不允许商业用途。

这是一种 source-available（源码可见）许可证，不是 OSI 认可的 Open Source license。商业使用需要先取得版权持有者的单独书面许可。完整条款见 [LICENSE](LICENSE)。
