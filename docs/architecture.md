# RelayA 架构说明

本文以当前代码为准，描述最小可交付链路的进程边界、数据流和恢复行为。它不是未来规划；如果文档与代码冲突，以代码和测试为准。

## 1. 产品边界

每台电脑运行一个 RelayA Desktop 和一个本机 Hub。Codex/Claude 通过 MCP 发起任务，接收方在 Desktop 中先接受任务，再选择本机项目目录和 Agent 执行。

```text
发起方 Codex/Claude
  → relay-mcp
  → 发起方 relay-hub
  → 加密 Hub-to-Hub 通道
  → 接收方 relay-hub
  → 接收方 Desktop 接受任务
  → 接收方 Desktop 选择项目目录和 Agent
  → 接收方 Codex/Claude 执行
  → 状态和结果回传
```

当前不包含多人讨论、Group 任务、云端中继和账户级身份系统。

## 2. 进程拓扑

```text
┌──────────────┐  MCP stdio  ┌──────────────┐  Local IPC    ┌──────────────┐
│ Codex/Claude │────────────▶│ relay-mcp    │──────────────▶│ relay-hub     │
└──────────────┘             └──────────────┘               │ Go service    │
                                                            └──────┬───────┘
                                                                   │
                    ┌──────────────────────────────────────────────┼────────┐
                    │                                              │        │
              ┌─────▼─────┐                                  ┌─────▼─────┐  │
              │ SQLite    │                                  │ REST/SSE  │  │
              └───────────┘                                  └─────┬─────┘  │
                                                                   │        │
                                                            ┌──────▼──────┐ │
                                                            │ React UI    │ │
                                                            └─────────────┘ │
                                                                   │        │
                                                            ┌──────▼──────┐ │
                                                            │ Codex/Claude│ │
                                                            │ local runner│ │
                                                            └─────────────┘ │
                                                                   │        │
                         UDP discovery + TCP encrypted peer channel ◀┘        │
                                                                            │
                         another RelayA Hub ◀───────────────────────────────┘
```

正式安装包的 Electron Shell 负责启动和停止 Hub，并打开本机回环页面。Electron 不拥有业务状态。

## 3. 组件职责

### relay-hub

代码入口：`src/backend/cmd/relay-hub/main.go`。

- 初始化 SQLite 和用户数据目录；
- 组装应用服务和基础设施；
- 提供 Desktop REST API、SSE 和 Local JSON-RPC；
- 维护任务、文件、成员、Agent、事件和连接状态；
- 通过局域网 Manager 做发现、握手、加密传输、ACK 和重试；
- 通过 Provider Detector/Runner 检测和启动本机 Codex/Claude。

### relay-mcp

代码入口：`src/backend/cmd/relay-mcp/main.go`。

它是无状态 MCP stdio 进程，只依赖一个 Hub Local JSON-RPC Client。它不打开 HTTP 端口，不访问 SQLite，不直接启动 Agent，也不参与局域网发现。

### Electron Desktop

代码目录：`desktop/`。

- 保证单实例；
- 为 Hub 分配本机动态回环 HTTP 端口；
- 启动 Hub 并等待健康检查；
- 打开 React 页面；
- 退出时停止自己启动的 Hub。

### React UI

代码目录：`src/frontend/`。

UI 只调用 Desktop REST API、SSE 和受限的 Electron 原生目录选择器，不直接访问数据库、Local IPC 或局域网连接。任务创建入口在 MCP，不在 UI；UI 负责查看任务、接受/拒绝任务、选择项目目录和本机 Agent。

## 4. 任务生命周期

### 发起方

1. MCP Client 调用 `team_delegate`。
2. `relay-mcp` 通过 Local JSON-RPC 调用 Hub。
3. Hub 校验目标成员、任务内容和输入文件。
4. SQLite 在同一事务中保存 Task 和第一条 outbox 消息。
5. Wire Delivery 从 outbox 发送 `task.create`。
6. 对方 Hub 持久化任务后返回 ACK；发起方标记已送达。

### 接收方

1. 接收方 Inbox 从本地投影读取任务。
2. 接收方选择接受或拒绝。
3. Hub 保存接受决定并向发起方发送业务状态消息。
4. 接受成功后选择本机项目目录和在线且空闲的 Codex 或 Claude。
5. Desktop 在一个事务中创建 Attempt、保存本机项目目录，并把 Task 从 `accepted` 推进为 `starting`；同一 revision 的 `task.start` 通知发起方。
6. Execution Queue 启动 Provider Runner；Runner 创建 durable session 后继续推进 Provider 状态。
7. Runner 读取 Codex/Claude 的流式 JSON 输出，保存会话、进度和最终结果。
8. 终态通过 Hub-to-Hub 消息回传给发起方。

## 5. 文件传输

任务上下文中的本机文件会先注册为 Artifact。发送方按 offer/chunk/complete 消息传输，接收方写入临时 `.part` 文件并校验 SHA-256；完整文件准备好后，接收方才允许开始执行任务。接受动作本身只认领任务，不创建本机 Attempt。

相同 Artifact 的重复 offer、chunk 或 complete 必须是幂等的。文件传输失败不会伪造为任务已就绪。

## 6. 局域网安全和发现

- UDP `239.255.90.65:39191` 用于发现 beacon；
- TCP `39192` 用于 peer 会话；
- 网络密钥不会写入 beacon；
- 每个安装实例持久化 Ed25519 身份；每次会话使用 X25519 临时密钥；双方用 network secret HMAC membership proof、身份签名和完整 transcript 的 HKDF 派生会话密钥；
- 业务帧使用 AES-GCM，方向、Hub ID、协议版本和单调 sequence 进入 AAD，重复、跳号、回退和篡改会话直接失败；
- peer snapshot revision 持久化到 SQLite，只有 snapshot 应用完成后才把 peer 标为 `authenticated` 和可路由；
- Desktop REST 默认只绑定 `127.0.0.1`；
- 连接口令不是账户身份系统，不能替代组织级鉴权。

如果组播或 TCP 被 VPN、访客网络或防火墙拦截，节点不会自动发现或不能建立可用连接。

## 7. 持久化和恢复

SQLite 是本机状态的持久化边界。outbox 消息保存发送尝试、下一次重试时间和 ACK 状态；Hub 重启后会继续处理到期消息。接收方以 message ID、任务 ID、Artifact ID 和 revision 做幂等处理，避免网络重试产生重复任务或重复文件。

当前仍然有意保留的限制：

- revision-gap 和 LAN snapshot/sequence 安全代码已有单元/事务/双端内存测试，但还没有两台真实安装包之间的端到端验收；
- 没有独立的长期进度事件存储模型；
- Provider 结果现在必须写入 Attempt 级受控 staging directory，并通过严格 `result-manifest.json` 生成 Result Artifact；`task.result` 会等待结果文件 `file.complete` ACK 后才发送；Desktop 下载前再次校验任务可见性、文件大小和 SHA-256。真实 Codex/Claude、双 Hub 结果回传和故障恢复仍未完成；
- 安装包已具备 macOS/Windows 目标构建入口，但签名、公证和双平台安装冒烟尚未在本机完成；
- 没有云端中继和账户级鉴权。

这些限制意味着当前只能把上述链路定义为代码级实现，不能宣称安装包之间已经可用。真实 Provider、双 Hub 故障恢复、故障注入、签名安装和目标平台 smoke 必须完成后，才能把它作为生产链路发布。
