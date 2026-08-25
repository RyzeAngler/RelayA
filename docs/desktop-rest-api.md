# RelayA Desktop REST API 接口清单

版本：v1.0
状态：与当前 `relay-hub` REST 实现同步
依据：`src/backend/infrastructure/inbound/restapi/`、`src/backend/application/desktop_models.go` 和 [架构说明](architecture.md)
范围：RelayA Desktop 与本机 RelayA Backend 之间的接口

## 1. 目标与边界

本文档定义实现 Overview、Inbox、Sent、Team、Agents、Settings 和全局顶部栏所需的 REST API。

产品边界如下：

- Desktop 只查询任务以及接受、拒绝任务。
- Desktop 不创建任务，不提供任务转交接口。
- 任务由 Codex 或 Claude Code 通过 `relay-mcp` 创建。
- 本文档只定义 Desktop 使用的 HTTP API；MCP Tool 和 Hub-to-Hub 协议不属于 REST API。
- API 只监听本机回环地址，Desktop 不直接访问 SQLite、LAN peer TCP 通道或 Agent Provider。

推荐调用链：

```text
React UI
  -> Electron BrowserWindow（正式包）或 Vite Dev Server（开发）
  -> http://127.0.0.1:{port}/api/v1
  -> Application Service
  -> SQLite / Peer Manager / Agent Manager
```

## 2. REST 约定

### 2.1 Base URL

```text
http://127.0.0.1:{port}/api/v1
```

生产环境必须满足：

- 只绑定 `127.0.0.1` 或使用等价的本机安全传输。
- API Token 默认关闭；如配置 `RELAYA_API_TOKEN`，所有非 health 请求必须携带相同的 Bearer Token。
- 不允许局域网设备直接访问 Desktop API。

### 2.2 通用请求头

| Header | 必填 | 说明 |
|---|---:|---|
| `Authorization: Bearer <token>` | 配置 Token 时是 | 本机 API 凭证；`health` 可豁免；未配置 Token 时不需要 |
| `Accept: application/json` | 是 | SSE 和媒体接口除外 |
| `Content-Type: application/json` | 写请求是 | 头像上传使用实际图片 MIME |
| `X-Request-ID` | 否 | 客户端请求追踪 ID；缺失时由服务端生成 |
| `Idempotency-Key` | 写请求是 | 防止重复接受、拒绝或保存 |
| `If-Match: "<revision>"` | 修改 Task/Settings 时是 | 资源的乐观并发版本 |

### 2.3 通用成功响应

所有 JSON 接口统一使用以下响应包：

```json
{
  "code": 0,
  "message": "OK",
  "data": {},
  "request_id": "req_01J60Y8W9SC47FQ9J3B4M6N2AZ"
}
```

### 2.4 通用失败响应

```json
{
  "code": 10001,
  "message": "invalid request parameter",
  "data": null,
  "details": [
    {
      "field": "page_size",
      "reason": "must be between 1 and 100"
    }
  ],
  "request_id": "req_01J60Y8W9SC47FQ9J3B4M6N2AZ"
}
```

约束：

- `code` 是 RelayA 全局稳定的自定义整数码，客户端不得根据 `message` 判断错误。
- HTTP Status 表达传输和协议语义，`code` 表达稳定的业务语义。
- `message` 仅用于日志和开发诊断，不直接作为最终本地化文案。
- 成功时 `code` 永远为 `0`。

### 2.5 全局自定义 Code

以下 Code 供全部接口复用，禁止每个接口自行定义重复含义的 Code。

| Code | 名称 | HTTP Status | 含义 |
|---:|---|---:|---|
| `0` | `OK` | 200/201 | 成功 |
| `10001` | `INVALID_ARGUMENT` | 400 | Path、Query、Header 或 Body 参数非法 |
| `10002` | `INVALID_JSON` | 400 | JSON 无法解析 |
| `10003` | `UNAUTHENTICATED` | 401 | 缺少或使用了无效的本机会话凭证 |
| `10004` | `FORBIDDEN` | 403 | 当前本机用户无权访问资源 |
| `10005` | `RESOURCE_NOT_FOUND` | 404 | 资源不存在 |
| `10006` | `METHOD_NOT_ALLOWED` | 405 | HTTP Method 不允许 |
| `10007` | `UNSUPPORTED_MEDIA_TYPE` | 415 | Content-Type 不支持 |
| `10008` | `REVISION_CONFLICT` | 412 | `If-Match` 与当前资源版本不一致 |
| `10009` | `IDEMPOTENCY_CONFLICT` | 409 | 同一幂等键被用于不同请求 |
| `10010` | `RATE_LIMITED` | 429 | 请求频率超过限制 |
| `10011` | `INTERNAL_ERROR` | 500 | 未分类内部错误 |
| `10012` | `SERVICE_UNAVAILABLE` | 503 | Hub、数据库或必要运行时不可用 |
| `10013` | `OPERATION_TIMEOUT` | 504 | 操作超时 |
| `20001` | `TASK_INVALID_STATE` | 409 | 当前 Task 状态不允许执行请求的迁移 |
| `20002` | `TASK_NOT_RECIPIENT` | 403 | 当前用户不是 Task 接收人 |
| `20003` | `TASK_ALREADY_DECIDED` | 409 | Task 已被接受或拒绝 |
| `20004` | `TASK_INPUT_FILES_UNAVAILABLE` | 409 | Task 输入文件尚未完整接收或校验失败 |
| `30001` | `AGENT_NOT_FOUND` | 404 | Agent 不存在 |
| `30002` | `AGENT_OFFLINE` | 409 | Agent 不在线，不能接受任务 |
| `30003` | `AGENT_BUSY` | 409 | Agent 正忙且当前策略不允许排队 |
| `30004` | `AGENT_NOT_LOCAL` | 409 | Agent 不属于当前设备 |
| `30005` | `AGENT_DETECTION_FAILED` | 500 | Agent 主动检测失败 |
| `40001` | `MEMBER_NOT_FOUND` | 404 | 团队成员不存在 |
| `40002` | `MEMBER_OFFLINE` | 409 | 团队成员离线 |
| `40003` | `MEMBER_CANNOT_RECEIVE` | 409 | 团队成员当前不能接收任务 |
| `50001` | `SETTINGS_INVALID` | 422 | 设置组合非法 |
| `50002` | `SETTINGS_PATH_UNAVAILABLE` | 422 | 数据目录或文件目录不可访问 |
| `50003` | `AVATAR_INVALID` | 422 | 头像格式、大小或尺寸非法 |
| `60001` | `MEDIA_NOT_FOUND` | 404 | 媒体不存在 |
| `60002` | `MEDIA_NOT_READY` | 409 | 媒体尚未完成同步 |
| `60003` | `MEDIA_INTEGRITY_ERROR` | 500 | 媒体完整性校验失败 |
| `70001` | `EVENT_CURSOR_EXPIRED` | 410 | SSE 恢复位置已过期，需要重新拉取页面数据 |

### 2.6 分页

Team 和 Task 列表使用页码分页，与页面分页控件一致。

请求参数：

```text
page=1&page_size=20
```

统一分页响应：

```json
{
  "page": 1,
  "page_size": 20,
  "total": 18,
  "total_pages": 1,
  "has_previous": false,
  "has_next": false
}
```

约束：

- `page` 默认 `1`。
- `page_size` 默认 `20`，最大 `100`。
- 数据更新可能造成页码结果移动；UI 收到相关 SSE 事件后应刷新当前页。

### 2.7 时间、大小和空值

- 所有时间使用 RFC 3339 UTC，例如 `2026-08-24T02:30:00Z`。
- UI 根据 Settings 中的时区显示本地时间和“2 分钟前”等相对时间。
- 文件大小统一使用整数 `size_bytes`，格式化为 MB/KB 由前端完成。
- 不存在的时间、当前任务、头像等字段返回 `null`，不返回空字符串。

### 2.8 外部枚举

#### Task 生命周期状态

```text
queued
pending_acceptance
accepted
starting
running
waiting_input
completed
rejected
failed
cancelled
```

同时返回用于 UI 卡片和筛选的 `status_group`：

| status | status_group |
|---|---|
| `queued`、`pending_acceptance` | `pending` |
| `accepted`、`starting`、`running`、`waiting_input` | `running` |
| `completed` | `completed` |
| `rejected` | `rejected` |
| `failed` | `failed` |
| `cancelled` | `cancelled` |

UI 根据当前 mailbox 显示文案：Inbox 的 `pending_acceptance` 显示“待处理”，Sent 的 `pending_acceptance` 显示“待对方接受”。

#### Agent

```text
agent_type: codex | claude
status: online | offline | degraded
availability: idle | busy | unavailable
```

REST DTO 对外统一使用 `claude`；后端领域中的 `claude-code` 只在内部使用。

#### Presence

```text
presence_status: online | offline
network_status: connected | disconnected | degraded
```

## 3. 接口总览

| 页面 | Method | Path | 用途 |
|---|---|---|---|
| 全局 | GET | `/api/v1/health` | Hub 健康检查 |
| 全局 | GET | `/api/v1/local-node` | 顶部栏当前用户与 RelayA 状态 |
| Overview | GET | `/api/v1/overview` | Overview 聚合数据 |
| Team | GET | `/api/v1/team/members` | 搜索、分页查询成员 |
| Team | GET | `/api/v1/team/members/{person_id}` | 成员详情和 Person→Device 关系 |
| Inbox/Sent | GET | `/api/v1/tasks` | 按 mailbox 查询任务列表 |
| Inbox/Sent | GET | `/api/v1/tasks/{task_id}` | 查询共享任务详情 |
| Inbox | PATCH | `/api/v1/tasks/{task_id}` | 接受或拒绝任务 |
| Agents | GET | `/api/v1/local-agents` | 本机 Agent 列表 |
| Agents | GET | `/api/v1/local-agents/{agent_id}` | 单个 Agent 最新状态 |
| Agents | POST | `/api/v1/agent-detections` | 创建一次 Agent 检测 |
| Settings | GET | `/api/v1/settings` | 查询全部设置 |
| Settings | PATCH | `/api/v1/settings` | 保存设置或设置默认 Agent |
| Settings | GET | `/api/v1/connection` | 查询局域网发现、口令指纹和已发现节点 |
| Settings | PATCH | `/api/v1/connection` | 设置或替换局域网共享口令（口令只写入不读出） |
| Settings | DELETE | `/api/v1/connection` | 清除口令并停止局域网发现 |
| Settings | PUT | `/api/v1/profile/avatar` | 上传或替换头像 |
| 公共资源 | GET | `/api/v1/media/{media_id}` | 获取成员头像等本地媒体 |
| 实时更新 | GET | `/api/v1/events/stream` | SSE 实时事件流 |

## 4. 全局接口

## 4.1 局域网连接

RelayA 不把局域网连接暴露为 Desktop REST 端口。REST 仍只绑定回环地址；本机服务之间使用独立的 LAN peer 端口。

发现和通信分成两层：

1. 每个已配置口令的 RelayA 每 3 秒向 IPv4 组播地址发送 beacon。beacon 只包含 RelayA/Person/Device 标识、peer 端口和口令指纹，不包含口令。
2. 收到相同指纹的 beacon 后，节点通过 peer TCP 端口建立连接，以 HMAC-SHA256 握手校验共享口令，并使用该口令派生的 AES-GCM 密钥加密长连接帧；连接上交换 `hello` 与 `heartbeat`。后续任务、Agent 和文件消息复用该连接的版本化 Hub 协议。

因此它不是共享数据库，也不是前端发起的“加入团队”；它是“组播发现 + 认证连接 + 心跳订阅”的本地网络存在性通道。没有配置口令时不发送 beacon，也不会接受 peer 会话。

### GET `/api/v1/connection`

返回：

```json
{
  "enabled": true,
  "key_configured": true,
  "key_fingerprint": "5f2c...8a10",
  "discovery_address": "239.255.90.65:39191",
  "peer_listen_address": "0.0.0.0:39192",
  "revision": 2,
  "peers": [
    {
      "hub_id": "hub_...",
      "person_id": "person_...",
      "display_name": "Alice",
      "device_name": "MacBook Pro",
      "address": "192.168.1.20",
      "port": 39192,
      "status": "online",
      "network_status": "connected",
      "latency_ms": 2,
      "last_seen_at": "2026-08-24T02:30:00Z"
    }
  ]
}
```

`key_fingerprint` 是 SHA-256 口令摘要的前 16 个十六进制字符，仅用于确认两台设备是否使用同一口令。API 永远不返回明文口令。

### PATCH `/api/v1/connection`

请求需要 `Idempotency-Key` 和 JSON body：

```json
{"key":"local-network-secret"}
```

口令长度限制为 3—256 个字符。更新后旧 peer 连接全部关闭，节点会使用新指纹重新开始广播和发现。

### DELETE `/api/v1/connection`

请求需要 `Idempotency-Key`。清除口令后停止广播、关闭 peer 连接，并返回 `key_configured: false`。

### 4.2 Hub 健康检查

**Path**

```text
/api/v1/health
```

**Method**

```text
GET
```

**Request**

- Header：无强制认证要求。
- Query：无。
- Body：无。

**Response — 200**

```json
{
  "code": 0,
  "message": "OK",
  "data": {
    "status": "online",
    "api_version": "v1",
    "protocol_version": "1",
    "app_version": "1.2.3",
    "server_time": "2026-08-24T02:30:00Z"
  },
  "request_id": "req_01J60Y8W9SC47FQ9J3B4M6N2AZ"
}
```

**Codes**

`0`、`10011`、`10012`

### 4.3 查询本机节点上下文

用于所有页面顶部栏，不应通过 Settings 接口间接获取。

**Path**

```text
/api/v1/local-node
```

**Method**

```text
GET
```

**Request**

- Query：无。
- Body：无。

**Response — 200**

```json
{
  "code": 0,
  "message": "OK",
  "data": {
    "person": {
      "person_id": "person_7f3a1c8e",
      "display_name": "林予安",
      "avatar_url": "/api/v1/media/media_avatar_01"
    },
    "device": {
      "device_id": "device_mbpro_01",
      "name": "MacBook Pro"
    },
    "relaya": {
      "hub_id": "hub_01",
      "name": "RelayA",
      "status": "online",
      "network_status": "connected",
      "latency_ms": 24,
      "listen_address": "127.0.0.1:9090",
      "app_version": "1.2.3",
      "protocol_version": "1"
    }
  },
  "request_id": "req_01J60Y8W9SC47FQ9J3B4M6N2AZ"
}
```

**Codes**

`0`、`10003`、`10011`、`10012`

## 5. Overview

### 5.1 查询 Overview 聚合数据

一个请求返回 Overview 页面所需的全部卡片，保证统计口径一致并减少首屏请求数。

**Path**

```text
/api/v1/overview
```

**Method**

```text
GET
```

**Request**

Query：

| 参数 | 类型 | 必填 | 默认值 | 说明 |
|---|---|---:|---|---|
| `recent_task_limit` | integer | 否 | `5` | 最近任务数量，范围 1–20 |
| `online_member_limit` | integer | 否 | `6` | 返回的在线成员头像数量，范围 1–20 |

Body：无。

**Response — 200**

```json
{
  "code": 0,
  "message": "OK",
  "data": {
    "relaya": {
      "hub_id": "hub_01",
      "name": "RelayA",
      "status": "online",
      "network_status": "connected",
      "latency_ms": 24
    },
    "task_counts": {
      "pending_inbox": 12,
      "running": 7,
      "completed_today": 128,
      "sent_today": 24,
      "timezone": "Asia/Shanghai",
      "day_started_at": "2026-08-23T16:00:00Z"
    },
    "recent_tasks": [
      {
        "task_id": "task_0824_0011",
        "title": "生成月度运营报告",
        "sender": {
          "person_id": "person_a91d2b44",
          "display_name": "周明远",
          "avatar_url": null
        },
        "recipient": {
          "person_id": "person_7f3a1c8e",
          "display_name": "林予安",
          "avatar_url": "/api/v1/media/media_avatar_01"
        },
        "status": "running",
        "status_group": "running",
        "updated_at": "2026-08-24T02:28:00Z"
      }
    ],
    "online_members": {
      "total": 9,
      "items": [
        {
          "person_id": "person_7f3a1c8e",
          "display_name": "林予安",
          "avatar_url": "/api/v1/media/media_avatar_01"
        }
      ]
    },
    "local_agents": [
      {
        "agent_id": "agent_codex_01",
        "agent_type": "codex",
        "display_name": "Codex",
        "version": "1.2.3",
        "status": "online",
        "availability": "busy",
        "current_task_id": "task_0824_0011",
        "probe_latency_ms": 18
      },
      {
        "agent_id": "agent_claude_01",
        "agent_type": "claude",
        "display_name": "Claude",
        "version": "1.2.1",
        "status": "online",
        "availability": "busy",
        "current_task_id": "task_0824_0010",
        "probe_latency_ms": 21
      }
    ],
    "generated_at": "2026-08-24T02:30:00Z"
  },
  "request_id": "req_01J60Y8W9SC47FQ9J3B4M6N2AZ"
}
```

统计口径：

- `pending_inbox`：当前用户作为接收方且状态为 `pending_acceptance` 的任务总数。
- `running`：当前设备正在执行的 `accepted/starting/running/waiting_input` 任务数。
- `completed_today`：按 Settings 时区计算、当前用户作为接收方且今日完成的任务数。
- `sent_today`：按 Settings 时区计算、当前用户今日发出的任务数。
- `recent_tasks`：当前用户作为发送方或接收方的任务，按 `updated_at DESC` 排序。

**Codes**

`0`、`10001`、`10003`、`10011`、`10012`

## 6. Team

### 6.1 查询团队成员

支持姓名、设备名、Person ID 搜索以及页码分页。

**Path**

```text
/api/v1/team/members
```

**Method**

```text
GET
```

**Request**

Query：

| 参数 | 类型 | 必填 | 默认值 | 说明 |
|---|---|---:|---|---|
| `query` | string | 否 | - | 匹配姓名、当前设备名或完整 Person ID |
| `presence_status` | string | 否 | - | `online` 或 `offline` |
| `can_receive_tasks` | boolean | 否 | - | 只返回能/不能接收任务的成员 |
| `page` | integer | 否 | `1` | 页码 |
| `page_size` | integer | 否 | `20` | 每页数量，最大 100 |
| `sort` | string | 否 | `-presence_status,-last_seen_at` | 支持 `display_name`、`last_seen_at`、`latency_ms`，前缀 `-` 表示降序 |

Body：无。

**Response — 200**

```json
{
  "code": 0,
  "message": "OK",
  "data": {
    "items": [
      {
        "person_id": "person_7f3a1c8e",
        "display_name": "林予安",
        "avatar_url": "/api/v1/media/media_avatar_01",
        "presence_status": "online",
        "current_device": {
          "device_id": "device_mbpro_01",
          "name": "MacBook Pro",
          "relaya_version": "1.2.3"
        },
        "latency_ms": 18,
        "can_receive_tasks": true,
        "cannot_receive_reason": null,
        "last_seen_at": "2026-08-24T02:30:00Z"
      },
      {
        "person_id": "person_e6b7a3d5",
        "display_name": "陈一航",
        "avatar_url": null,
        "presence_status": "offline",
        "current_device": null,
        "latency_ms": null,
        "can_receive_tasks": false,
        "cannot_receive_reason": "offline",
        "last_seen_at": "2026-08-24T01:12:00Z"
      }
    ],
    "pagination": {
      "page": 1,
      "page_size": 20,
      "total": 18,
      "total_pages": 1,
      "has_previous": false,
      "has_next": false
    }
  },
  "request_id": "req_01J60Y8W9SC47FQ9J3B4M6N2AZ"
}
```

`cannot_receive_reason` 枚举：

```text
offline | no_compatible_device | no_supported_agent | receive_disabled | protocol_incompatible
```

**Codes**

`0`、`10001`、`10003`、`10011`、`10012`

### 6.2 查询团队成员详情

**Path**

```text
/api/v1/team/members/{person_id}
```

**Method**

```text
GET
```

**Request**

- Path：`person_id`，必填。
- Query：无。
- Body：无。

**Response — 200**

```json
{
  "code": 0,
  "message": "OK",
  "data": {
    "person_id": "person_7f3a1c8e",
    "display_name": "林予安",
    "avatar_url": "/api/v1/media/media_avatar_01",
    "timezone": "Asia/Shanghai",
    "presence_status": "online",
    "latency_ms": 18,
    "can_receive_tasks": true,
    "cannot_receive_reason": null,
    "last_seen_at": "2026-08-24T02:30:00Z",
    "current_device_id": "device_mbpro_01",
    "devices": [
      {
        "device_id": "device_mbpro_01",
        "name": "MacBook Pro",
        "hostname": "linyuan-mbp",
        "os": "darwin",
        "arch": "arm64",
        "relaya": {
          "hub_id": "hub_peer_01",
          "status": "online",
          "app_version": "1.2.3",
          "protocol_version": "1",
          "last_seen_at": "2026-08-24T02:30:00Z"
        }
      }
    ]
  },
  "request_id": "req_01J60Y8W9SC47FQ9J3B4M6N2AZ"
}
```

说明：页面仅展示成员及设备关系，不提供创建任务或转交任务操作。

**Codes**

`0`、`10001`、`10003`、`40001`、`10011`、`10012`

## 7. Inbox 与 Sent

### 7.1 查询任务列表

Inbox 和 Sent 使用同一个 Task 集合，通过 `mailbox` 过滤，禁止建立两套任务实体。

**Path**

```text
/api/v1/tasks
```

**Method**

```text
GET
```

**Request**

Query：

| 参数 | 类型 | 必填 | 默认值 | 说明 |
|---|---|---:|---|---|
| `mailbox` | string | 是 | - | `inbox` 或 `sent` |
| `status_group` | string | 否 | - | `pending,running,completed,rejected,failed,cancelled`，逗号分隔 |
| `page` | integer | 否 | `1` | 页码 |
| `page_size` | integer | 否 | `20` | 每页数量，最大 100 |
| `sort` | string | 否 | Inbox 为 `-received_at`，Sent 为 `-created_at` | 支持 `created_at`、`received_at`、`updated_at` |

示例：

```text
GET /api/v1/tasks?mailbox=inbox&status_group=pending&page=1&page_size=20&sort=-received_at
```

Body：无。

**Response — 200**

```json
{
  "code": 0,
  "message": "OK",
  "data": {
    "items": [
      {
        "task_id": "task_0824_0011",
        "title": "生成月度运营报告",
        "sender": {
          "person_id": "person_a91d2b44",
          "display_name": "周明远",
          "avatar_url": null
        },
        "recipient": {
          "person_id": "person_7f3a1c8e",
          "display_name": "林予安",
          "avatar_url": "/api/v1/media/media_avatar_01"
        },
        "created_at": "2026-08-24T02:28:00Z",
        "received_at": "2026-08-24T02:28:01Z",
        "updated_at": "2026-08-24T02:28:01Z",
        "status": "pending_acceptance",
        "status_group": "pending",
        "revision": 2
      }
    ],
    "pagination": {
      "page": 1,
      "page_size": 20,
      "total": 12,
      "total_pages": 1,
      "has_previous": false,
      "has_next": false
    }
  },
  "request_id": "req_01J60Y8W9SC47FQ9J3B4M6N2AZ"
}
```

说明：

- Inbox 仅返回 `recipient.person_id` 等于当前本机 Person ID 的任务。
- Sent 仅返回 `sender.person_id` 等于当前本机 Person ID 的任务。
- 发件方尚未收到接收 ACK 时，`received_at` 可以为 `null`。

**Codes**

`0`、`10001`、`10003`、`10004`、`10011`、`10012`

### 7.2 查询任务详情

**Path**

```text
/api/v1/tasks/{task_id}
```

**Method**

```text
GET
```

**Request**

- Path：`task_id`，必填。
- Query：`include=eligible_agents` 可选。Inbox 详情使用该参数一次取得 Agent 选择项；Sent 不需要。
- Body：无。

示例：

```text
GET /api/v1/tasks/task_0824_0011?include=eligible_agents
```

**Response Header**

```text
ETag: "2"
```

**Response — 200**

```json
{
  "code": 0,
  "message": "OK",
  "data": {
    "task_id": "task_0824_0011",
    "payload": {
      "title": "生成月度运营报告",
      "description": "请基于 2026 年 7 月的运营数据，生成一份月度运营报告。",
      "input_files": [
        {
          "file_id": "file_01",
          "name": "2026-07-运营数据汇总.xlsx",
          "mime_type": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
          "size_bytes": 2516582,
          "availability": "ready"
        },
        {
          "file_id": "file_02",
          "name": "渠道投放数据明细.csv",
          "mime_type": "text/csv",
          "size_bytes": 1887436,
          "availability": "ready"
        },
        {
          "file_id": "file_03",
          "name": "用户行为事件字典.md",
          "mime_type": "text/markdown",
          "size_bytes": 327680,
          "availability": "ready"
        }
      ],
      "expected_result": "请输出一份完整的月度运营报告（PDF），页数控制在 15 页以内。"
    },
    "sender": {
      "person_id": "person_a91d2b44",
      "display_name": "周明远",
      "avatar_url": null
    },
    "recipient": {
      "person_id": "person_7f3a1c8e",
      "display_name": "林予安",
      "avatar_url": "/api/v1/media/media_avatar_01"
    },
    "created_at": "2026-08-24T02:28:00Z",
    "received_at": "2026-08-24T02:28:01Z",
    "updated_at": "2026-08-24T02:28:01Z",
    "status": "pending_acceptance",
    "status_group": "pending",
    "assigned_agent_id": null,
    "revision": 2,
    "permissions": {
      "can_accept": true,
      "can_reject": true
    },
    "eligible_agents": [
      {
        "agent_id": "agent_codex_01",
        "agent_type": "codex",
        "display_name": "Codex",
        "status": "online",
        "availability": "idle",
        "current_task_id": null,
        "selectable": true,
        "unavailable_reason": null
      },
      {
        "agent_id": "agent_claude_01",
        "agent_type": "claude",
        "display_name": "Claude",
        "status": "online",
        "availability": "busy",
        "current_task_id": "task_0824_0010",
        "selectable": false,
        "unavailable_reason": "busy"
      }
    ]
  },
  "request_id": "req_01J60Y8W9SC47FQ9J3B4M6N2AZ"
}
```

`input_files[].availability` 枚举：

```text
transferring | ready | missing | corrupted
```

**Codes**

`0`、`10001`、`10003`、`10004`、`10005`、`10011`、`10012`

### 7.3 接受或拒绝任务

严格使用 Task 资源的部分更新，不定义 `/accept`、`/reject` 等动作式路径。

**Path**

```text
/api/v1/tasks/{task_id}
```

**Method**

```text
PATCH
```

**Request Headers**

```text
Content-Type: application/json
Idempotency-Key: decision_task_0824_0011_01
If-Match: "2"
```

**Request — 接受任务**

```json
{
  "status": "accepted",
  "assigned_agent_id": "agent_codex_01"
}
```

**Request — 拒绝任务**

```json
{
  "status": "rejected"
}
```

约束：

- 此版本只允许把 `pending_acceptance` 更新为 `accepted` 或 `rejected`。
- 接受时必须提供 `assigned_agent_id`；拒绝时不得提供。
- 服务端从本机 Profile 推导操作人和设备，客户端不得传 `actor_id` 或 `device_id`。
- Agent 必须属于本机设备并且 `selectable=true`。
- Task、Attempt、Event 和可靠投递 Outbox 必须在同一数据库事务内提交。
- 接受成功后，服务端异步启动 Agent；响应中的状态可以是 `accepted`，后续通过 SSE 变为 `starting/running`。

**Response Header**

```text
ETag: "3"
```

**Response — 200**

```json
{
  "code": 0,
  "message": "OK",
  "data": {
    "task_id": "task_0824_0011",
    "status": "accepted",
    "status_group": "running",
    "assigned_agent_id": "agent_codex_01",
    "accepted_at": "2026-08-24T02:31:00Z",
    "updated_at": "2026-08-24T02:31:00Z",
    "revision": 3
  },
  "request_id": "req_01J60Y8W9SC47FQ9J3B4M6N2AZ"
}
```

**Codes**

`0`、`10001`、`10002`、`10003`、`10004`、`10008`、`10009`、`20001`、`20002`、`20003`、`20004`、`30001`、`30002`、`30003`、`30004`、`10011`、`10012`、`10013`

## 8. Agents

### 8.1 查询本机 Agent 列表

**Path**

```text
/api/v1/local-agents
```

**Method**

```text
GET
```

**Request**

Query：

| 参数 | 类型 | 必填 | 说明 |
|---|---|---:|---|
| `agent_type` | string | 否 | `codex` 或 `claude` |

Body：无。

说明：GET 只读取最新缓存状态，不主动启动检测进程；“重新检测”使用 `POST /agent-detections`。

**Response — 200**

```json
{
  "code": 0,
  "message": "OK",
  "data": {
    "items": [
      {
        "agent_id": "agent_codex_01",
        "agent_type": "codex",
        "display_name": "Codex",
        "capability_label": "code_execution",
        "version": "1.2.3",
        "status": "online",
        "availability": "busy",
        "current_task": {
          "task_id": "task_0824_0011",
          "title": "生成月度运营报告"
        },
        "last_heartbeat_at": "2026-08-24T02:29:00Z",
        "probe_latency_ms": 18,
        "is_default": true
      },
      {
        "agent_id": "agent_claude_01",
        "agent_type": "claude",
        "display_name": "Claude",
        "capability_label": "conversation_reasoning",
        "version": "1.2.1",
        "status": "online",
        "availability": "busy",
        "current_task": {
          "task_id": "task_0824_0010",
          "title": "分析用户留存趋势"
        },
        "last_heartbeat_at": "2026-08-24T02:28:00Z",
        "probe_latency_ms": 21,
        "is_default": false
      }
    ],
    "checked_at": "2026-08-24T02:30:00Z"
  },
  "request_id": "req_01J60Y8W9SC47FQ9J3B4M6N2AZ"
}
```

**Codes**

`0`、`10001`、`10003`、`10011`、`10012`

### 8.2 查询单个 Agent 状态

**Path**

```text
/api/v1/local-agents/{agent_id}
```

**Method**

```text
GET
```

**Request**

- Path：`agent_id`，必填。
- Query：无。
- Body：无。

**Response — 200**

```json
{
  "code": 0,
  "message": "OK",
  "data": {
    "agent_id": "agent_codex_01",
    "agent_type": "codex",
    "display_name": "Codex",
    "capability_label": "code_execution",
    "version": "1.2.3",
    "status": "online",
    "availability": "busy",
    "current_task": {
      "task_id": "task_0824_0011",
      "title": "生成月度运营报告"
    },
    "last_heartbeat_at": "2026-08-24T02:29:00Z",
    "probe_latency_ms": 18,
    "is_default": true,
    "capabilities": {
      "start": true,
      "resume": true,
      "cancel": true,
      "stream_events": true,
      "structured_output": true,
      "human_input": true
    }
  },
  "request_id": "req_01J60Y8W9SC47FQ9J3B4M6N2AZ"
}
```

**Codes**

`0`、`10001`、`10003`、`30001`、`10011`、`10012`

### 8.3 创建一次 Agent 检测

将“重新检测”建模为 Agent Detection 资源，而不是动作式 `/agents/detect`。

**Path**

```text
/api/v1/agent-detections
```

**Method**

```text
POST
```

**Request Headers**

```text
Content-Type: application/json
Idempotency-Key: agent_detection_20260824_103000
```

**Request**

```json
{
  "agent_types": ["codex", "claude"]
}
```

`agent_types` 省略或为空数组时检测全部受支持 Agent。

**Response — 201**

```json
{
  "code": 0,
  "message": "OK",
  "data": {
    "detection_id": "detection_01J60Z7M5A9C3B2D4E6F8G0H1J",
    "status": "completed",
    "started_at": "2026-08-24T02:30:00Z",
    "completed_at": "2026-08-24T02:30:01Z",
    "results": [
      {
        "agent_type": "codex",
        "detected": true,
        "agent_id": "agent_codex_01",
        "version": "1.2.3",
        "status": "online",
        "probe_latency_ms": 18,
        "error": null
      },
      {
        "agent_type": "claude",
        "detected": true,
        "agent_id": "agent_claude_01",
        "version": "1.2.1",
        "status": "online",
        "probe_latency_ms": 21,
        "error": null
      }
    ]
  },
  "request_id": "req_01J60Y8W9SC47FQ9J3B4M6N2AZ"
}
```

若单个 Agent 检测失败但整体检测完成，仍返回 `code=0`，在对应 `results[].error` 中描述；仅当检测服务整体无法运行时返回 `30005`。

**Codes**

`0`、`10001`、`10002`、`10003`、`10007`、`10009`、`30005`、`10011`、`10012`、`10013`

## 9. Settings

### 9.1 查询设置

**Path**

```text
/api/v1/settings
```

**Method**

```text
GET
```

**Request**

- Query：无。
- Body：无。

**Response Header**

```text
ETag: "7"
```

**Response — 200**

```json
{
  "code": 0,
  "message": "OK",
  "data": {
    "profile": {
      "person_id": "person_7f3a1c8e",
      "display_name": "林予安",
      "avatar_url": "/api/v1/media/media_avatar_01"
    },
    "relaya": {
      "hub_id": "hub_01",
      "name": "RelayA",
      "status": "online",
      "listen_address": "127.0.0.1:9090",
      "network_status": "connected",
      "latency_ms": 23
    },
    "default_agent_id": "agent_codex_01",
    "default_agent_type": "codex",
    "storage": {
      "data_directory": "/Users/linyuan/Library/Application Support/RelayA/data",
      "file_directory": "/Users/linyuan/Library/Application Support/RelayA/files"
    },
    "notifications": {
      "task_received": true,
      "task_completed": true
    },
    "timezone": "Asia/Shanghai",
    "last_saved_at": "2026-08-24T02:30:00Z",
    "revision": 7
  },
  "request_id": "req_01J60Y8W9SC47FQ9J3B4M6N2AZ"
}
```

**Codes**

`0`、`10003`、`10011`、`10012`

### 9.2 保存设置

Settings 页面“保存设置”和 Agents 页面“设置默认 Agent”都修改同一个 Settings 资源。

**Path**

```text
/api/v1/settings
```

**Method**

```text
PATCH
```

**Request Headers**

```text
Content-Type: application/json
Idempotency-Key: settings_save_20260824_103000
If-Match: "7"
```

**Request**

所有字段均可选，只提交发生变化的字段：

```json
{
  "profile": {
    "display_name": "林予安"
  },
  "relaya": {
    "name": "RelayA"
  },
  "default_agent_id": "agent_codex_01",
  "storage": {
    "data_directory": "/Users/linyuan/Library/Application Support/RelayA/data",
    "file_directory": "/Users/linyuan/Library/Application Support/RelayA/files"
  },
  "notifications": {
    "task_received": true,
    "task_completed": true
  }
}
```

约束：

- `person_id`、RelayA 运行状态、监听地址和网络状态是只读字段，不允许通过此接口修改。
- 目录浏览由 Desktop 原生文件选择器完成；接口只接收选定后的绝对路径。
- 后端保存前必须验证目录存在、可写且不互相冲突。
- `default_agent_id` 必须属于当前设备。
- 修改存储目录可能需要重启 Hub，必须通过响应明确告知。

**Response Header**

```text
ETag: "8"
```

**Response — 200**

```json
{
  "code": 0,
  "message": "OK",
  "data": {
    "settings": {
      "profile": {
        "person_id": "person_7f3a1c8e",
        "display_name": "林予安",
        "avatar_url": "/api/v1/media/media_avatar_01"
      },
      "relaya": {
        "hub_id": "hub_01",
        "name": "RelayA",
        "status": "online",
      "listen_address": "127.0.0.1:9090",
        "network_status": "connected",
        "latency_ms": 23
      },
      "default_agent_id": "agent_codex_01",
      "default_agent_type": "codex",
      "storage": {
        "data_directory": "/Users/linyuan/Library/Application Support/RelayA/data",
        "file_directory": "/Users/linyuan/Library/Application Support/RelayA/files"
      },
      "notifications": {
        "task_received": true,
        "task_completed": true
      },
      "timezone": "Asia/Shanghai",
      "last_saved_at": "2026-08-24T02:31:00Z",
      "revision": 8
    },
    "restart_required": true,
    "restart_fields": ["storage.data_directory", "storage.file_directory"]
  },
  "request_id": "req_01J60Y8W9SC47FQ9J3B4M6N2AZ"
}
```

**Codes**

`0`、`10001`、`10002`、`10003`、`10007`、`10008`、`10009`、`30001`、`30004`、`50001`、`50002`、`10011`、`10012`

### 9.3 上传或替换头像

头像是 Profile 的单例子资源，使用 `PUT` 表示完整替换。

**Path**

```text
/api/v1/profile/avatar
```

**Method**

```text
PUT
```

**Request Headers**

```text
Content-Type: image/png
Idempotency-Key: avatar_update_20260824_103000
```

**Request Body**

图片二进制内容。支持：

- `image/png`
- `image/jpeg`
- `image/webp`

限制：最大 5 MiB，解码后最大 4096×4096。

**Response — 200**

```json
{
  "code": 0,
  "message": "OK",
  "data": {
    "media_id": "media_avatar_02",
    "avatar_url": "/api/v1/media/media_avatar_02",
    "mime_type": "image/png",
    "size_bytes": 183420,
    "updated_at": "2026-08-24T02:31:00Z"
  },
  "request_id": "req_01J60Y8W9SC47FQ9J3B4M6N2AZ"
}
```

**Codes**

`0`、`10003`、`10007`、`10009`、`50003`、`10011`、`10012`

## 10. 媒体资源

### 10.1 获取媒体

用于本机头像和已同步的远端成员头像。Task 输入文件仅显示元数据，不通过该接口下载。

**Path**

```text
/api/v1/media/{media_id}
```

**Method**

```text
GET
```

**Request**

- Path：`media_id`，必填。
- Header：支持 `If-None-Match`。
- Query：无。
- Body：无。

**Response — 200**

成功响应为图片二进制，不使用 JSON 包装：

```text
Content-Type: image/png
Content-Length: 183420
Cache-Control: private, max-age=3600
ETag: "sha256-5e884898..."
```

缓存命中返回 `304 Not Modified`。失败响应仍使用全局 JSON 错误包和自定义 Code。

**Codes**

`0`、`10003`、`60001`、`60002`、`60003`、`10011`、`10012`

## 11. 实时事件

### 11.1 订阅事件流

使用 Server-Sent Events。页面首次进入时先调用对应 GET 接口取得快照，再订阅事件并按事件类型刷新相关 Query。

**Path**

```text
/api/v1/events/stream
```

**Method**

```text
GET
```

**Request Headers**

```text
Accept: text/event-stream
Authorization: Bearer <token>
Last-Event-ID: event_1023
```

`Last-Event-ID` 可选，用于断线恢复。

**Request Query**

| 参数 | 类型 | 必填 | 说明 |
|---|---|---:|---|
| `types` | string | 否 | 逗号分隔，如 `task.*,peer.*,agent.*,settings.*` |

**Response — 200**

```text
Content-Type: text/event-stream
Cache-Control: no-cache
Connection: keep-alive

id: event_1024
event: task.updated
data: {"code":0,"message":"OK","data":{"event_id":"event_1024","type":"task.updated","resource_type":"task","resource_id":"task_0824_0011","revision":4,"occurred_at":"2026-08-24T02:31:01Z"},"request_id":"req_stream_01"}

```

事件类型：

```text
task.received
task.updated
task.completed
task.failed
peer.updated
peer.online
peer.offline
agent.updated
agent.heartbeat
settings.updated
```

事件只携带失效提示和最少摘要，不作为最终数据源。刷新规则：

| 事件 | 刷新资源 |
|---|---|
| `task.*` | Overview、对应 Task、Inbox/Sent 当前页、Agents |
| `peer.*` | Overview、Team、Local Node |
| `agent.*` | Overview、Agents、待处理 Task 的 eligible agents |
| `settings.updated` | Settings、Local Node、Overview |

如果 `Last-Event-ID` 已超过服务端事件保留窗口，建立连接时返回 HTTP 410 和 `code=70001`；客户端重新拉取页面快照后再订阅。

**Codes**

`0`、`10001`、`10003`、`70001`、`10011`、`10012`

## 12. UI 不应调用的内部能力

以下能力是页面能正常工作的前提，但不作为 Desktop REST API 暴露：

### 12.1 relay-mcp

- 查询 Team Person ID 和接收能力。
- 创建任务及 Context Bundle。
- 上传或引用 Task 输入文件。
- 查询发出任务的状态和结果。
- 取消由当前用户发出的任务。

Desktop 不提供 `POST /api/v1/tasks`；否则会突破“任务只能由 Codex/Claude Code 通过 relay-mcp 发起”的产品边界。

### 12.2 Hub-to-Hub

- Peer 发现、身份交换、在线心跳、RTT 测量（已由本机 LAN Manager 提供，但不作为 Desktop REST 的写接口）。
- Task 创建、接受、拒绝、启动、进度、完成、失败和取消同步。
- 输入文件可靠传输和 SHA-256 完整性校验。
- ACK、Outbox 重试、幂等消费和 revision gap snapshot 对账。

### 12.3 Agent Provider

- Codex/Claude 安装和版本检测。
- Endpoint 注册、心跳和能力探测。
- Session 创建、启动、恢复、取消和异常退出处理。
- Provider 原生事件到统一 Task 状态的转换。
- Result Bundle 生成、保存和回传。

## 13. 当前实现状态

本文档中的主要 REST 资源已经由当前代码提供：

| 能力 | 当前实现位置 | 状态 |
| --- | --- | --- |
| 统一 envelope、错误码、request ID | `restapi/response.go`、`server.go` | 已实现 |
| health、local-node、overview | `restapi/handlers.go` | 已实现 |
| Team 成员和详情 | `restapi/handlers.go`、`sqlite/desktop_queries.go` | 已实现 |
| Inbox / Sent 任务列表和详情 | `restapi/handlers.go`、`application/desktop_service.go` | 已实现 |
| Task 接受/拒绝、ETag、If-Match、幂等 | `restapi/handlers.go`、`application/task_service.go` | 已实现 |
| Agents 和检测 | `restapi/handlers.go`、`provider/detector.go` | 已实现 |
| Settings、头像和媒体 | `restapi/handlers.go`、SQLite repositories | 已实现 |
| LAN Connection 设置和节点摘要 | `restapi/handlers.go`、`platform/lan/manager.go` | 已实现 |
| SSE 资源事件和有限游标恢复 | `restapi/events.go`、`platform/eventbus/bus.go` | 已实现 |
| 正式模式静态文件和 SPA fallback | `restapi/server.go` 的 `StaticDir` | 已实现 |

以下不是 Desktop REST API 的缺陷，而是产品边界或后续集成项：

1. 任务创建、查询、等待和取消由 `relay-mcp` 提供，不增加 `POST /api/v1/tasks`。
2. Hub-to-Hub 任务可靠投递、ACK/Outbox 重试、输入文件传输和结果同步由 Hub 协议负责，不属于 Desktop REST；当前仍有 revision-gap 自动恢复和独立进度事件模型等限制，详见[架构说明](architecture.md)。
3. API Token 当前是可选的本机联调凭证，不是账户认证系统；正式部署仍必须保持 REST 只绑定回环地址。
4. Desktop REST 不负责安装包更新、代码签名、公证或 Provider 安装。

## 14. 验收要点

- 任意页面刷新后均能独立恢复，不依赖前端内存中的前一页数据。
- Team 搜索同时匹配姓名、设备名和完整 Person ID，分页总数正确。
- Inbox 与 Sent 使用相同 Task ID 和详情模型。
- 同一 Task 被两个窗口同时接受时，只允许一个 `If-Match` 请求成功。
- 离线、忙碌或非本机 Agent 不能被非法分配。
- Settings 保存失败时不产生部分更新。
- SSE 断线重连不丢失关键状态；Cursor 过期时可以通过重新拉取快照恢复。
- 所有 JSON 错误均使用本文件定义的全局自定义 Code。
- Desktop 中不存在创建任务或从 Team 页面发起转交的 REST 接口；这项能力属于 `relay-mcp`。

## 15. 代码变更时的同步要求

修改 REST Handler、Application DTO 或前端 API Client 时，应同步检查：

1. 本文档中的路径、方法、请求头、响应字段和错误码。
2. `src/backend/application/desktop_models.go` 与 `src/frontend/src/types/api.ts` 是否仍一致。
3. `tests/backend/infrastructure/inbound/restapi/server_test.go` 是否覆盖新的成功、鉴权、并发和幂等行为。
4. [RelayA 使用说明](user-guide.md) 和 [架构说明](architecture.md) 是否仍准确描述页面可执行的操作和当前产品边界。
