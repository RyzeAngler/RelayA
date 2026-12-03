---
doc_type: public
title: "Suxuan 架构说明"
audience: developer
last_verified_at: 2026-12-02
source_of_truth:
  - "desktop/main.cjs"
  - "src/backend/cmd/suxuan-studio/"
  - "src/backend/studio/"
  - "src/backend/cmd/suxuan-hub/"
---

# Suxuan 架构说明

本文说明本机多 Agent 工作台与局域网任务委派的进程边界、数据流和恢复行为。

## 1. 产品边界

每台电脑的 Suxuan Desktop 独立托管 React 页面，并分别管理 `suxuan-studio` 与 `suxuan-hub`。Studio 提供本机项目聊天室、本机智能体发现、后台服务管理和只读用量监控；Hub 保留局域网跨设备任务委派。两者使用独立端口、凭据、IPC 端点和数据库。

本机聊天室内置支持 Codex（`codex`）、Antigravity CLI（`antigravity`）、DeepSeek Harness（`deepseek-harness`）与 Claude Code（`claude`），并支持通过受信任目录中的 `suxuan-adapter.json` 清单与 `suxuan.adapter.v1`（stdio NDJSON）纯通道协议加载外置 CLI 适配器插件（详见 [CLI Adapter 插件开发与接入规范](adapter-plugins.md)）。跨机任务继续由 Codex/Claude 通过 MCP 发起，接收方在 Desktop 中接受任务、选择本机项目目录和执行 Agent：

```text
发起方 Codex/Claude
  → suxuan-mcp
  → 发起方 suxuan-hub
  → 加密 Hub-to-Hub 通道
  → 接收方 suxuan-hub
  → 接收方 Desktop 接受任务
  → 接收方 Desktop 选择项目目录和 Agent
  → 接收方 Codex/Claude 执行
  → 状态和结果回传
```

本机多 Agent 聊天室与跨设备任务分别保存。跨设备任务仍为一位发起人和一位接收人，当前没有跨设备 Group 聊天、云端中继或账户级身份系统。

## 2. 进程拓扑

```mermaid
flowchart TB
    Electron[Electron] --> Static[独立回环静态服务]
    Static --> UI[React UI]
    Electron --> Hub[suxuan-hub]
    Electron --> Studio[suxuan-studio]
    UI <-->|REST / SSE| Hub
    UI <-->|REST / SSE| Studio
    Hub --> HubDB[(hub.db)]
    Studio --> StudioDB[(studio.db)]
    Hub <-->|加密 LAN| Peer[另一台电脑的 Hub]
    HubMCP[suxuan-mcp] -->|Local IPC| Hub
    StudioMCP[suxuan-studio-mcp] -->|只读 Local IPC| Studio
    Studio --> Drivers[Codex / agy / dsh 原生 CLI]
    Studio --> Daemons[受管后台服务进程树]
```

Electron先启动绑定`127.0.0.1:0`的静态服务，建立双服务启动所需的origin，再打开窗口；双后端并行启动。某个后端失败只更新该服务的诊断状态；页面和另一后端继续运行。重试会发布新地址与随机 Token，前端据此重建对应 Client 和 SSE。

## 3. 组件职责

### suxuan-hub

代码入口：`src/backend/cmd/suxuan-hub/main.go`。

- 初始化 SQLite 和用户数据目录；
- 组装应用服务和基础设施；
- 提供 Desktop REST API、SSE 和 Local JSON-RPC；
- 维护任务、文件、成员、Agent、事件和连接状态；
- 通过局域网 Manager 做发现、握手、加密传输、ACK 和重试；
- 通过 Provider Detector/Runner 检测和启动本机 Codex/Claude。

### suxuan-mcp

代码入口：`src/backend/cmd/suxuan-mcp/main.go`。

它是无状态 MCP stdio 进程，只依赖一个 Hub Local JSON-RPC Client。它不打开 HTTP 端口，不访问 SQLite，不直接启动 Agent，也不参与局域网发现。

### Electron Desktop

代码目录：`desktop/`。

- 保证单实例；
- 独立提供只读静态文件服务，限制目录穿越；
- 分别为 Hub 与 Studio 分配回环 HTTP 端口和随机 32 字节凭据；
- 通过受限preload的`services.getState/restart/onStateChange`发布状态，仅服务ready时附带该服务的Token；
- 通过私有stdin为双后端传入凭据，移除管理Token环境变量；Agent、版本探测和后台服务启动器再次过滤管理凭据，保留工具原生认证；
- 允许单个后端失败后重试，退出时关闭所拥有的后端和静态服务。

### suxuan-studio 与 suxuan-studio-mcp

代码入口：`src/backend/cmd/suxuan-studio/`、`src/backend/cmd/suxuan-studio-mcp/`。

Studio 的业务代码位于 `src/backend/studio/`，按 domain、application、infrastructure 分层。项目、房间、消息、共识、交接检查点、后台服务和用量写入独立 `studio.db`。数据库启用WAL与外键；表、列和查询索引均纳入严格结构预检，兼容的旧聊天消息表在事务中迁移，未知或损坏的结构会报告错误。可排序的SQLite时间列统一保存UTC与定长9位纳秒。

`suxuan-studio-mcp`是独立stdio桥，只提供读取共识、已提交消息和Git Diff的三个工具，经Studio私有IPC调用应用层`StudioReader`端口，不访问SQLite。LocalRPC响应校验JSON-RPC版本和请求ID，直接解码原始JSON，保留int64精度。打包资源中，它与 `suxuan-studio` 一同位于 `resources/suxuan-studio/`。

### React UI

代码目录：`src/frontend/`。

UI 只调用 REST、SSE 和受限的 Electron 原生 IPC，不直接访问数据库或 LAN。Studio 的「工作台」「智能体」「用量监控」分别负责协作、本机发现和进程管理、只读消耗展示；原跨机任务入口继续调用 Hub。跨机任务创建通过 `suxuan-mcp`，本机聊天室发言通过 Studio REST。

### 本机协作与会话交接

- 项目根目录规范化为本机可访问目录的真实路径；同一目录不重复注册。普通目录跳过 Git Diff，不跳过基于规范路径的文件重叠检测。
- 同一 `room_agent` 串行执行并持有一个原生 `provider_session_id`，后续轮次 resume 该 ID。不同 Agent 可并行执行，不使用项目级单写锁。
- 普通发言将这条用户消息的正文原样交给选中的每个 CLI。排队任务保留各自的原文，续聊使用成员绑定的原生会话；聊天室序号、项目共识、其他成员发言和交接摘要都保存在 Studio，供显式查询或交接使用。
- 旧版写入的 `context_synced` 仍能随历史消息读取。普通发言使用原文后，Studio 不再为它写入共识同步回执。
- 流式正文按 4 KiB 或 75 ms 合并落库和广播。提供方暂时静默时，到时也会推送待显示文字。公开的工具步骤单独保存，原生身份和存储提示在变化时更新。
- 用户消息与每个接收成员的 queued 回复在同一事务中保存。同一房间的提交 ID 支持安全重试，成员取得执行权后进入 streaming。进入终态时，同一消息 ID 在事务中取得新的单调序号，使较慢回答也能被已推进的增量游标读取。客户端按 ID 合并，并重新排序。
- 文件重叠提醒基于实际工具事件中的规范路径；Git 状态与 Diff 是项目级证据，不直接把其他写入者的变更算到某个 Agent。
- 「开启新会话」先冻结已提交历史的 `cutoff_seq`，生成摘要，再原子写检查点、归档旧 Session ID、清空当前 Session ID，并将游标置为 cutoff。摘要失败或取消时，保存的 Session ID 和游标保持原值；用户后续提交的消息仍按各自的正文发送。

服务启动时探测支持的可执行文件和协议，刷新成功后一次性替换本机清单。成员加入、执行和模型目录使用这份清单，模型选择保存在会话成员上。具备共享能力的 Codex 由 Studio 持有 App Server。原生 TUI 通过本机 Unix socket 接入同一 thread，窗格断开只释放该观察连接。其他驱动通过 Studio SSE 提供其公开的结构化步骤。CLI 继续使用自己的配置与认证。

### 后台服务与用量

受管后台服务由 Studio 创建并持有进程树，正常停止后可重启。外部进程扫描只显示白名单工具；终止要求短期身份令牌和显式确认，并重新校验进程身份、隔离进程组和保护条件。当前进程、祖先进程、交互终端和其他受保护进程只供查看；Windows 外部进程缺少已验证的 Job 所有权时只读。

用量从 CLI 结构化事件归一化、按 Agent／项目／room_agent 查询。OpenAI 与 DeepSeek 的 cached 是 input 子集；agy 的 input 与 cache_read 互斥，分别按相邻会话累计值做差后再相加，step 级 usage 不重复记账。agy 口径由真实三轮结果发现并用计数 fixture 回归，不能套用 OpenAI 的缓存子集规则。上下文、成本、TTFT、TPS 和十类构成没有充分数据时保持未知。配额只读取显式 `SUXUAN_STUDIO_QUOTA_FILE` 文件，每30秒刷新；瞬时错误记录诊断并在下一周期重试，源失败或旧池消失时保留原快照并标stale，当前没有内置厂商订阅配额接口。

## 4. 任务生命周期

### 发起方

1. MCP Client 调用 `team_delegate`。
2. `suxuan-mcp` 通过 Local JSON-RPC 调用 Hub。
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
- 双后端各自校验 Host、Bearer 和精确匹配的单一回环 UI Origin，禁止 CORS 通配符；Studio 的 health 与 SSE 也需要 Bearer；
- 连接口令不是账户身份系统，不能替代组织级鉴权。

如果组播或 TCP 被 VPN、访客网络或防火墙拦截，节点不会自动发现或不能建立可用连接。

## 7. 持久化和恢复

`hub.db` 与 `studio.db` 分别构成两项本机业务的持久化边界。Hub 的 outbox 保存发送尝试、下一次重试时间和 ACK 状态；Hub 重启后继续处理到期消息。Studio 重启后把中断的 streaming 轮次标为失败，不虚报生成完成，也不凭旧 PID 认领进程。Studio SSE 是实时通知，断线后重新读取 REST 快照，不依赖事件历史重放。

当前仍然有意保留的限制：

- revision-gap 和 LAN snapshot/sequence 安全代码已有单元/事务/双端内存测试，但还没有两台真实安装包之间的端到端验收；
- 没有独立的长期进度事件存储模型；
- Provider 结果现在必须写入 Attempt 级受控 staging directory，并通过严格 `result-manifest.json` 生成 Result Artifact；`task.result` 会等待结果文件 `file.complete` ACK 后才发送；Desktop 下载前再次校验任务可见性、文件大小和 SHA-256。真实 Codex/Claude、双 Hub 结果回传和故障恢复仍未完成；
- 安装包已具备 macOS/Windows 目标构建入口，但签名、公证和双平台安装冒烟尚未在本机完成；
- 没有云端中继和账户级鉴权。

Studio 的已验证边界同样需要区分：CLI 版本探测不代表认证成功；DSH 已验证原生 SDK 的跨进程 Session 恢复与锁释放，模型调用仍需要用户配置有效凭据。Codex 和 agy 的原生 CLI 会话可续聊，但原生桌面应用侧边栏的可见性不能由 Suxuan 保证。Windows 工作台和安装流程尚未完成真机验证。

这些限制意味着上述跨机链路仍属于代码级实现，不能宣称两台真实安装包之间已经可用。跨机 Provider 执行、双 Hub 故障恢复、故障注入、签名安装和目标平台 smoke 必须完成后，才能把它作为生产链路发布。
