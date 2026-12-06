---
doc_type: public
title: "Suxuan Desktop REST API 接口清单"
audience: api
last_verified_at: 2026-12-06
source_of_truth:
  - "src/backend/infrastructure/inbound/restapi/"
  - "src/backend/studio/infrastructure/inbound/restapi/"
  - "src/backend/studio/domain/"
---

# Suxuan Desktop REST API 接口清单

版本：v1.0
状态：与当前 Hub 和 Studio REST 实现同步
依据：`src/backend/infrastructure/inbound/restapi/`、`src/backend/studio/infrastructure/inbound/restapi/` 和[架构说明](architecture.md)
范围：第 1–15 节为跨设备任务 Hub `/api/v1`；[第 16 节](#16-studio-api)为本机工作台 Studio `/api/studio/v1`。两者使用独立端口、Token 和响应错误码约定。

## 1. 目标与边界

第 1–15 节定义 Hub 的 Overview、Inbox、Sent、Team、Agents、Settings 和全局顶部栏 REST API。本机工作台的项目、聊天室、CLI 配置、后台服务与用量接口见第 16 节。

产品边界如下：

- Desktop 只查询任务以及接受、拒绝任务。
- Desktop 不创建跨机 Task，不提供跨机任务转交接口；本机聊天室消息由 Studio 创建。
- 任务由 Codex 或 Claude Code 通过 `suxuan-mcp` 创建。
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
- 正式运行必须配置 API Token；Electron 每次启动 Hub 时生成随机 Token，并通过受信任的 preload 注入 UI。
- 所有非 health 请求必须同时满足：Host 是当前回环 HTTP 地址、Origin 为空或等于配置的允许 Origin，并携带正确的 Bearer Token。
- 不允许局域网设备直接访问 Desktop API。

### 2.2 通用请求头

| Header | 必填 | 说明 |
|---|---:|---|
| `Authorization: Bearer <token>` | health 外必填 | 本机 API 凭证；Token 缺失或不匹配返回 `10003` |
| `Accept: application/json` | 是 | SSE 和媒体接口除外 |
| `Content-Type: application/json` | 写请求是 | 头像上传使用实际图片 MIME |
| `X-Request-ID` | 否 | 客户端请求追踪 ID；缺失时由服务端生成 |
| `Idempotency-Key` | 写请求是 | 防止重复接受、拒绝、执行或保存 |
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

- `code` 是 Hub 命名空间的自定义整数码，客户端不得根据 `message` 判断错误；Studio 使用第 16 节的独立约定。
- HTTP Status 表达传输和协议语义，`code` 表达稳定的业务语义。
- `message` 仅用于日志和开发诊断，不直接作为最终本地化文案。
- 成功时 `code` 永远为 `0`。

### 2.5 Hub 自定义 Code

以下 Code 供 `/api/v1` 接口复用；不适用于 Studio `/api/studio/v1`。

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
| `30002` | `AGENT_OFFLINE` | 409 | Agent 不在线，不能执行任务 |
| `30003` | `AGENT_BUSY` | 409 | Agent 正忙且当前策略不允许排队 |
| `30004` | `AGENT_NOT_LOCAL` | 409 | Agent 不属于当前设备 |
| `30005` | `AGENT_DETECTION_FAILED` | 500 | Agent 主动检测失败 |
| `30006` | `AGENT_UNAVAILABLE` | 409 | Agent 当前不可用于执行 |
| `40001` | `MEMBER_NOT_FOUND` | 404 | 团队成员不存在 |
| `40002` | `MEMBER_OFFLINE` | 409 | 团队成员离线 |
| `40003` | `MEMBER_CANNOT_RECEIVE` | 409 | 团队成员当前不能接收任务 |
| `50001` | `SETTINGS_INVALID` | 422 | 设置组合非法 |
| `50002` | `SETTINGS_PATH_UNAVAILABLE` | 422 | 数据目录或文件目录不可访问 |
| `50003` | `AVATAR_INVALID` | 422 | 头像格式、大小或尺寸非法 |
| `60001` | `MEDIA_NOT_FOUND` | 404 | 媒体不存在 |
| `60002` | `MEDIA_NOT_READY` | 409 | 媒体尚未完成同步 |
| `60003` | `MEDIA_INTEGRITY_ERROR` | 500 | 媒体完整性校验失败 |
| `60004` | `ARTIFACT_NOT_READY` | 409 | 结果文件尚未完成接收或校验 |
| `60005` | `ARTIFACT_INTEGRITY_ERROR` | 500 | 结果文件完整性校验失败 |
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

### 2.9 写请求幂等语义

服务端先以 `Idempotency-Key + Method + Path + 请求体摘要` 原子登记处理中的请求，再执行业务操作。相同键、相同请求在完成后返回原始响应，并带 `Idempotency-Replayed: true`；相同键用于不同请求返回 `10009`。另一个请求在同一键仍处于处理中时返回 `503` 和 `10012`，不会重复执行，也不会伪造业务成功。处理标记会持久化到 SQLite；如果进程在业务操作后、响应保存前崩溃，重试仍会被拒绝并要求人工检查，不会再次执行可能已完成的副作用。

### 2.8 外部枚举

#### Task 生命周期状态

```text
queued
pending_acceptance
accepted
starting
running
completed
rejected
failed
cancelled
```

同时返回用于 UI 卡片和筛选的 `status_group`：

| status | status_group |
|---|---|
| `queued`、`pending_acceptance` | `pending` |
| `accepted`、`starting`、`running` | `running` |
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
| 全局 | GET | `/api/v1/local-node` | 顶部栏当前用户与 Suxuan 状态 |
| Overview | GET | `/api/v1/overview` | Overview 聚合数据 |
| Team | GET | `/api/v1/team/members` | 搜索、分页查询成员 |
| Team | GET | `/api/v1/team/members/{person_id}` | 成员详情和 Person→Device 关系 |
| Inbox/Sent | GET | `/api/v1/tasks` | 按 mailbox 查询任务列表 |
| Inbox/Sent | GET | `/api/v1/tasks/{task_id}` | 查询共享任务详情 |
| Inbox | PATCH | `/api/v1/tasks/{task_id}` | 接受或拒绝任务 |
| Inbox | POST | `/api/v1/tasks/{task_id}/attempts` | 选择本机项目并开始执行 |
| Sent | POST | `/api/v1/tasks/{task_id}/cancel` | 请求取消本机发出的任务 |
| Agents | GET | `/api/v1/local-agents` | 本机 Agent 列表 |
| Agents | GET | `/api/v1/local-agents/{agent_id}` | 单个 Agent 最新状态 |
| Agents | POST | `/api/v1/agent-detections` | 创建一次 Agent 检测 |
| Settings | GET | `/api/v1/settings` | 查询全部设置 |
| Settings | PATCH | `/api/v1/settings` | 保存设置或设置默认 Agent |
| Settings | GET | `/api/v1/connection` | 查询局域网发现、口令指纹和已发现节点 |
| Settings | PATCH | `/api/v1/connection` | 设置或替换 256-bit 局域网网络密钥（密钥只写入不读出） |
| Settings | DELETE | `/api/v1/connection` | 清除口令并停止局域网发现 |
| Settings | PUT | `/api/v1/profile/avatar` | 上传或替换头像 |
| 公共资源 | GET | `/api/v1/media/{media_id}` | 获取成员头像等本地媒体 |
| 结果文件 | GET | `/api/v1/artifacts/{artifact_id}` | 下载当前用户有权访问且已校验完成的任务结果文件 |
| 实时更新 | GET | `/api/v1/events/stream` | SSE 实时事件流 |

## 4. 全局接口

## 4.1 局域网连接

Suxuan 不把局域网连接暴露为 Desktop REST 端口。REST 仍只绑定回环地址；本机服务之间使用独立的 LAN peer 端口。

发现和通信分成两层：

1. 每个已配置网络密钥的 Suxuan 每 3 秒向 IPv4 组播地址发送 beacon。beacon 只包含临时实例 nonce、peer 端口和版本信息，不包含人员、设备、Agent、密钥或密钥指纹。
2. 收到 beacon 后，节点通过 peer TCP 端口建立连接，以 HMAC-SHA256 challenge-response 校验网络密钥，再用双方 Hub ID、握手 nonce 和确认 nonce 派生 AES-GCM 会话密钥加密长连接帧。身份和共享 Agent 只在加密通道内通过 `peer.snapshot` 交换。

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
    "suxuan": {
      "hub_id": "hub_01",
      "name": "Suxuan",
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
    "suxuan": {
      "hub_id": "hub_01",
      "name": "Suxuan",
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
- `running`：当前设备正在执行的 `accepted/starting/running` 任务数。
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
          "suxuan_version": "1.2.3"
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
        "suxuan": {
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
      "expected_result": "请输出一份完整的月度运营报告（PDF），页数控制在 15 页以内。",
      "context_items": [
        {
          "kind": "fact",
          "title": "报告范围",
          "text": "仅覆盖 2026 年 7 月。"
        }
      ]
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
      "can_reject": true,
      "can_execute": false
    },
    "eligible_agents": [
      {
        "agent_id": "agent_codex_01",
        "agent_type": "codex",
        "display_name": "Codex",
        "status": "online",
        "availability": "idle",
        "current_task_id": null,
        "capabilities": {
          "start": true,
          "resume": true,
          "cancel": true,
          "stream_events": true
        },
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

仅记录接受或拒绝决策时，仍使用 Task 资源的部分更新。桌面端的「接受并执行」使用 `POST /api/v1/tasks/{task_id}/accept-and-execute`，同时携带 `If-Match`、`Idempotency-Key` 和 JSON `{agent_id,local_project_path}`。成功返回 `200` 和最新任务详情，初始状态为 `starting`；仅在目录、输入文件、智能体等条件验证通过后才提交接受决定和 Attempt。用于重试的幂等键应保持不变。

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
  "status": "accepted"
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
- 接受只负责认领任务，不选择 Agent、不创建 Attempt、不启动进程；请求中不得提供 `assigned_agent_id` 或项目路径。
- 服务端从本机 Profile 推导操作人和设备，客户端不得传 `actor_id` 或 `device_id`。
- 接受成功后响应状态为 `accepted`，`permissions.can_execute=true`，客户端随后调用执行接口。接受 revision 只代表认领，不代表已经选择本机项目或启动 Provider。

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
    "assigned_agent_id": null,
    "accepted_at": "2026-08-24T02:31:00Z",
    "updated_at": "2026-08-24T02:31:00Z",
    "revision": 3,
    "permissions": {
      "can_accept": false,
      "can_reject": false,
      "can_execute": true
    }
  },
  "request_id": "req_01J60Y8W9SC47FQ9J3B4M6N2AZ"
}
```

**Codes**

`0`、`10001`、`10002`、`10003`、`10004`、`10008`、`10009`、`20001`、`20002`、`20003`、`20004`、`10011`、`10012`、`10013`

### 7.4 选择项目并开始执行

接受成功后，接收方 Desktop 使用本机原生目录选择器选择项目目录，再调用此接口创建执行 Attempt。项目路径只在接收方本地使用，不能进入任务 wire 或返回给发起方。

**Path**

```text
/api/v1/tasks/{task_id}/attempts
```

**Method**

```text
POST
```

**Request Headers**

```text
Content-Type: application/json
Idempotency-Key: execute_task_0824_0011_01
If-Match: "3"
```

**Request**

```json
{
  "agent_id": "agent_codex_01",
  "local_project_path": "/absolute/path/report"
}
```

Windows 示例：

```json
{
  "agent_id": "agent_claude_01",
  "local_project_path": "C:\\absolute\\path\\demo"
}
```

约束：

- Task 必须属于当前接收者、状态为 `accepted`，且尚未存在当前 Attempt。
- `agent_id` 必须属于本机设备、在线、空闲并支持启动。
- `local_project_path` 必须是本机存在的目录和平台合法绝对路径。
- 所有输入文件必须已经 ready 并通过完整性校验。
- Task、Attempt、Agent assignment 和 `starting` 状态在同一数据库事务内提交；路径不会写入跨节点 Task 快照。
- 执行接口成功返回时状态为 `starting`，并已通过同一 revision 的 `task.start` 通知发起方；本机执行协调器随后推进 `running`。

**Response — 200**

返回完整 `TaskDetail`。成功响应中状态为 `starting`，`assigned_agent_id` 为所选 Agent，`permissions.can_execute=false`；这表示执行 Attempt 已持久化，Provider 进程尚不代表已经成功启动。

**Codes**

`0`、`10001`、`10002`、`10003`、`10004`、`10008`、`10009`、`10011`、`10012`、`10013`、`20001`、`20002`、`20004`、`30001`、`30002`、`30003`、`30004`、`30006`

### 7.5 请求取消已发出任务

取消只允许任务发起方调用。任务处于 `queued` 时会直接进入 `cancelled`；任务已经送达或执行中时只记录 `cancel_requested_at` 并发送取消请求，直到接收方确认 Provider 进程树停止后才进入 `cancelled`。

**Path**

```text
/api/v1/tasks/{task_id}/cancel
```

**Method**

```text
POST
```

**Request Headers**

```text
Idempotency-Key: cancel_task_0824_0011_01
```

Body 为空。响应返回完整 `TaskDetail`，可用其 `status`、`cancel_requested_at` 和 `revision` 更新界面。目标方、已完成、已拒绝、已失败或已取消的任务不会被伪造为可取消。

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
      "stream_events": true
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
    "suxuan": {
      "hub_id": "hub_01",
      "name": "Suxuan",
      "status": "online",
      "listen_address": "127.0.0.1:9090",
      "network_status": "connected",
      "latency_ms": 23
    },
    "default_agent_id": "agent_codex_01",
    "default_agent_type": "codex",
    "storage": {
      "data_directory": "/absolute/path/Suxuan/data",
      "file_directory": "/absolute/path/Suxuan/files"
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

调用方可用 `default_agent_id` 修改默认执行智能体。设置页分别提交资料、存储或通知字段。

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
  "suxuan": {
    "name": "Suxuan"
  },
  "default_agent_id": "agent_codex_01",
  "storage": {
    "data_directory": "/absolute/path/Suxuan/data",
    "file_directory": "/absolute/path/Suxuan/files"
  },
  "notifications": {
    "task_received": true,
    "task_completed": true
  }
}
```

约束：

- `person_id`、Suxuan 运行状态、监听地址和网络状态是只读字段，不允许通过此接口修改。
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
      "suxuan": {
        "hub_id": "hub_01",
        "name": "Suxuan",
        "status": "online",
      "listen_address": "127.0.0.1:9090",
        "network_status": "connected",
        "latency_ms": 23
      },
      "default_agent_id": "agent_codex_01",
      "default_agent_type": "codex",
      "storage": {
        "data_directory": "/absolute/path/Suxuan/data",
        "file_directory": "/absolute/path/Suxuan/files"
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

### 10.2 下载任务结果文件

结果文件只允许通过任务详情中返回的 `artifact_id` 下载。服务端会再次确认当前本机用户是任务发起方或接收方、Artifact 状态为 `ready`，并在打开文件时校验大小和 SHA-256；发送方原始路径和接收方本地路径都不会进入响应。

**Path**

```text
/api/v1/artifacts/{artifact_id}
```

**Method**

```text
GET
```

**Response — 200**

成功响应为文件二进制，并支持 HTTP Range：

```text
Content-Type: text/plain
Content-Disposition: attachment; filename*=UTF-8''result.txt
Content-Length: 183420
Cache-Control: private, max-age=3600
ETag: "sha256-5e884898..."
```

`If-None-Match` 命中返回 `304 Not Modified`。文件大小或哈希不一致返回 `60005 ARTIFACT_INTEGRITY_ERROR`；文件尚未 ready 返回 `60004 ARTIFACT_NOT_READY`；不属于当前用户可见任务的 ID 统一返回资源不存在。

**Codes**

`0`、`10003`、`10004`、`10005`、`60004`、`60005`、`10011`、`10012`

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

如果客户端读取速度跟不上事件生产速度，服务端会关闭该 SSE 连接；客户端应保留最后收到的事件 ID，使用 `Last-Event-ID` 重连并从保留窗口补发。无法补发时按 HTTP 410 处理，重新拉取各页面快照。

**Codes**

`0`、`10001`、`10003`、`70001`、`10011`、`10012`

## 12. UI 不应调用的内部能力

以下能力是页面能正常工作的前提，但不作为 Desktop REST API 暴露：

### 12.1 suxuan-mcp

- 查询 Team Person ID 和接收能力。
- 创建任务及 Context Bundle。
- 上传或引用 Task 输入文件。
- 查询发出任务的状态和结果。
- 取消由当前用户发出的任务。

Desktop 不提供 `POST /api/v1/tasks`；否则会突破“任务只能由 Codex/Claude Code 通过 suxuan-mcp 发起”的产品边界。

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
| 接收方项目目录、Agent assignment、`starting` 和 `task.start` | `restapi/handlers.go`、`application/desktop_service.go`、`application/task_service.go` | 已实现 |
| Agents 和检测 | `restapi/handlers.go`、`provider/detector.go` | 已实现 |
| Settings、头像和媒体 | `restapi/handlers.go`、SQLite repositories | 已实现 |
| 结果 Artifact 下载、权限和完整性校验 | `restapi/handlers.go`、`application/desktop_service.go`、`sqlite/desktop_queries.go` | 已实现 |
| LAN Connection 设置和节点摘要 | `restapi/handlers.go`、`platform/lan/manager.go` | 已实现 |
| SSE 资源事件和有限游标恢复 | `restapi/events.go`、`platform/eventbus/bus.go` | 已实现 |
| 正式模式静态文件和 SPA fallback | `restapi/server.go` 的 `StaticDir` | 已实现 |

以下不是 Desktop REST API 的缺陷，而是产品边界或后续集成项：

1. 任务创建、查询、等待和取消由 `suxuan-mcp` 提供，不增加 `POST /api/v1/tasks`。
2. Hub-to-Hub 任务可靠投递、ACK/Outbox 重试、输入文件传输和结果同步由 Hub 协议负责，不属于 Desktop REST；当前仍有 revision-gap 自动恢复和独立进度事件模型等限制，详见[架构说明](architecture.md)。
3. API Token 是本机进程间凭证，不是账户认证系统；正式部署仍必须保持 REST 只绑定回环地址。源码开发可通过 Makefile 的显式开发 Token 和 `-allowed-origin` 联调。
4. Desktop REST 不负责安装包更新、代码签名、公证或 Provider 安装。

## 14. 验收要点

- 任意页面刷新后均能独立恢复，不依赖前端内存中的前一页数据。
- Team 搜索同时匹配姓名、设备名和完整 Person ID，分页总数正确。
- Inbox 与 Sent 使用相同 Task ID 和详情模型。
- 同一 Task 被两个窗口同时接受时，只允许一个 `If-Match` 请求成功。
- 同一个 Agent 被两个并发执行请求选择时，只允许一个 Task 进入 `accepted/starting/running`；另一个请求返回 `30003 AGENT_BUSY`。
- 执行请求成功返回 `starting`，Task assignment 和 `task.start` 使用连续 revision，不出现不可恢复的 revision gap。
- 同一个幂等键的并发写请求最多执行一次；处理中重试返回 `10012`，完成后重试返回原始响应。
- 离线、忙碌或非本机 Agent 不能被非法分配。
- Settings 保存失败时不产生部分更新。
- SSE 断线重连不丢失关键状态；Cursor 过期时可以通过重新拉取快照恢复。
- Hub JSON 错误使用第 2 节定义的 Hub Code。
- Desktop 中不存在创建任务或从 Team 页面发起转交的 REST 接口；这项能力属于 `suxuan-mcp`。
- 结果文件只有在 `ready` 且通过本地大小/SHA-256 校验时才允许下载；输入文件仍只展示元数据。

## 15. 代码变更时的同步要求

修改 REST Handler、Application DTO 或前端 API Client 时，应同步检查：

1. 本文档中的路径、方法、请求头、响应字段和错误码。
2. `src/backend/application/desktop_models.go` 与 `src/frontend/src/types/api.ts` 是否仍一致。
3. `tests/backend/infrastructure/inbound/restapi/server_test.go` 是否覆盖新的成功、鉴权、并发和幂等行为。
4. [Suxuan 使用说明](user-guide.md) 和 [架构说明](architecture.md) 是否仍准确描述页面可执行的操作和当前产品边界。

## 16. Studio API

### 16.1 地址、认证和响应

Studio 独立监听 `http://127.0.0.1:{studio_port}/api/studio/v1`。开发默认端口为 `9091`；Electron 使用动态端口，并通过 preload 发布 Studio 专属 Token。Hub 的端口和 Token 不能代替 Studio 配置。

所有 Studio 路由，包括 health、SSE，都要求 `Authorization: Bearer <studio_token>`。请求 Host 必须等于监听的 `127.0.0.1:port`；有 Origin 时必须精确匹配配置的单一回环 Origin。合法 CORS 预检不要求 Bearer。

JSON 成功响应为 `{"code":0,"message":"OK","data":...}`；错误为 `{"code":10001,"message":"...","data":null}`。Studio 没有 Hub 的 `request_id`、`details`、`Idempotency-Key` 或 `If-Match` 约定；共识修改使用Body中的`revision`并在数据库中原子比较更新；并发同版本只有一个成功，删除后旧更新不会重新创建条目。写入 Body 为一个 JSON 对象，未知字段、连续多个 JSON 值及超过 1 MiB 的内容被拒绝。

| HTTP | Studio code | 含义 |
| --- | --- | --- |
| `200` / `201` | `0` | 成功；创建资源使用 `201` |
| `400` | `10001` | 参数、JSON、配置或 Agent 类型非法 |
| `413` | `10001` | JSON请求体超过1 MiB，包括首个对象后的超限输入 |
| `401` | `10002` | Studio Bearer 缺失或不匹配 |
| `403` | `10003` | Host 不匹配，或未明确确认终止外部进程 |
| `404` | `10006` | 业务资源或后台动作不存在 |
| `409` | `10007` | 资源冲突、Agent 忙、终态提交中、版本冲突、交接快照变化或进程身份失效／受保护 |
| `408` | `10008` | 请求取消或超时 |
| `502` | `10009` | `NEW_SESSION_SUMMARY_FAILED`，交接摘要未成功，原会话保留 |
| `500` / `503` | `10005` | 内部操作失败；数据库不健康或关闭中时为 `503` |

不匹配的 Origin 由 CORS 层直接返回 `403`；未知路径／方法可能由 HTTP 路由器返回普通 `404`／`405`，不保证 JSON 包。客户端先检查 HTTP 状态和 Content-Type，再解析业务响应。

### 16.2 路由清单

下表路径均接在 `/api/studio/v1` 后，返回值均指 `data`。

| 方法 | 路径 | 请求或查询 | 返回 |
| --- | --- | --- | --- |
| GET | `/health` | 无 | `{status:"ok",service:"suxuan-studio"}` |
| GET | `/events` | SSE | 见 16.7 |
| GET | `/projects` | 无 | `{projects: Project[]}` |
| POST | `/projects` | `{name,root_path,budget_limit_usd}` | `Project`，`201` |
| GET | `/projects/{id}` | 无 | `Project` |
| GET | `/projects/{id}/diff` | 无 | `GitDiff` |
| PATCH | `/projects/{id}` | 可选 `name`、`budget_limit_usd` | 更新后的 `Project` |
| DELETE | `/projects/{id}` | 无 | `{id}` |
| GET | `/projects/{id}/rooms` | 无 | `{rooms: RoomSummary[]}` |
| POST | `/projects/{id}/rooms` | `{title?,agents?,host_agent_type?}`。可选主持人按已选成员的类型指定，与初始成员一起保存。空名称待首条用户消息保存后自动生成 | `Room`，`201` |
| GET | `/rooms/{id}` | 无 | `{room: Room,agents: RoomAgent[]}` |
| PATCH | `/rooms/{id}` | `{title}` | 更新后的 `Room` |
| DELETE | `/rooms/{id}` | 无 | `{id}` |
| GET | `/rooms/{id}/agents` | 无 | `{agents: RoomAgent[]}` |
| POST | `/rooms/{id}/agents` | `{agent_type,display_name,model_name?,reasoning_effort?,fast_mode?}`；`agents` 初始成员同结构 | `RoomAgent`，`201` |
| PATCH | `/room-agents/{id}` | 可选 `{model_name,reasoning_effort,fast_mode}` | 更新后的 `RoomAgent`，Session ID 保持不变 |
| POST | `/room-agents/{id}/terminal` | 可选 `{cols,rows}` | `{terminal_id,ws_path,command,session_id}`，`201` |
| DELETE | `/room-agents/{id}/terminal` | 无 | 关闭该成员的全部观察连接 |
| DELETE | `/terminals/{terminalID}` | 无 | 释放指定窗格的观察连接 |
| DELETE | `/room-agents/{id}` | 无 | `{id}` |
| GET | `/rooms/{id}/messages` | 可选 `after_seq`，非负整数，默认 `0` | `{messages: RoomMessage[]}` |
| POST | `/rooms/{id}/messages` | 见 16.3 | 已保存的用户 `RoomMessage`，`201` |
| POST | `/rooms/{id}/cancel` | 无 Body | `{id}` |
| POST | `/room-agents/{id}/stop-turn` | 无 Body | `{id}` |
| POST | `/room-agents/{id}/new-session` | 无 Body | `{agent: RoomAgent,checkpoint: RolloverCheckpoint}` |
| GET | `/rooms/{id}/git-diff` | 无 | `GitDiff` |
| GET | `/projects/{id}/consensus` | 无 | `{items: ConsensusItem[]}` |
| POST | `/projects/{id}/consensus` | `{category,title,content,source_message_id?,pinned?}` | `ConsensusItem`，`201` |
| PATCH | `/consensus/{id}` | 必填当前 `revision`；其余同创建字段，可部分修改 | 更新后的 `ConsensusItem` |
| DELETE | `/consensus/{id}` | 无 | `{id}` |
| GET | `/agents/catalog` | 无 | `{agents: CatalogEntry[], adapter_dirs: string[], diagnostics: string[]}` |
| POST | `/agents/catalog/refresh` | 无 Body | 重新扫描受信任目录与内置 CLI，返回 `{agents: CatalogEntry[], adapter_dirs: string[], diagnostics: string[]}` |
| GET | `/agents/{type}/release` | 无 | `{status, installed, latest?, source?}`。以最近一次本机扫描获得的 CLI 版本，按语义版本与官方发布源比较。 |
| GET | `/agents/{type}/models` | 无 | `ModelCatalog`；能力由返回字段声明。探测失败时返回可选的 `probe_failed: true` 和实际错误；客户端可重试 |
| GET | `/background-services` | 无 | `{services: BackgroundService[]}` |
| POST | `/background-services` | `{name,command,args,working_dir,port_hint}` | `BackgroundService`，`201` |
| DELETE | `/background-services` | `{id}` | `{id}` |
| GET | `/background-services/{id}` | 无 | `BackgroundService` |
| DELETE | `/background-services/{id}` | 无 | `{id}` |
| POST | `/background-services/{id}/{action}` | `action` 为 `start`、`stop`、`restart`；无 Body | `BackgroundService` |
| GET | `/background-services/discovered` | 无 | `{processes: DiscoveredProcess[]}` |
| POST | `/background-services/discovered/{pid}/terminate` | `{identity,confirmed:true}` | `{pid}` |
| GET | `/usage/overview` | 无 | `{agents: AgentSummary[],total_tokens,observed_at}` |
| GET | `/usage/agents/{type}/summary` | 可选 `project_id`、`room_agent_id` | `AgentSummary` |
| GET | `/usage/agents/{type}/capabilities` | 可选 `project_id`、`room_agent_id`、`kind` | `{agent_type,items: CapabilityUsageItem[]}` |
| POST | `/usage/refresh` | 无 Body | 刷新配额后的用量 Overview |

创建 Studio 成员时，从 `GET /agents/catalog` 选择同时满足 `available: true` 和 `capabilities.studio_chat: true` 的 `agent_type`。内置驱动有 `codex`、`antigravity`、`deepseek-harness` 和 `claude`，本机插件使用自己的 ID。创建项目要求可访问的本机目录，保存规范化后的根目录；同一路径不能重复注册。项目 PATCH 不允许修改 `root_path`。`budget_limit_usd` 为非负预算偏好，当前不执行自动停机或计费扣款。

创建会话携带成员时，响应 `Room.project_sync` 按 Agent 类型给出本次同步结果；单独添加成员时，`RoomAgent.project_sync` 是单个结果。结果格式为 `{status:"registered"|"cwd_only",target?:string}`。Codex 配置解析或写入失败时请求报错，不创建对应的会话或成员。

### 16.3 消息、增量与会话交接

工作台通过 `POST /rooms/{id}/runs` 提交协作消息。请求体包含当前 `session_id`、`content_markdown` 和 `client_submission_id`。例如，`@{member-id:成员名} 检查 README` 引用房间中的成员。也可传 `agent_ids` 或 `mention_all` 指定接收者。用相同标识重试同一请求会得到原 Run，使用过期会话或用同一标识更改内容会返回冲突。

| 操作 | 请求 | 返回 |
| --- | --- | --- |
| 提交任务 | `POST /rooms/{id}/runs` | Run，含 `id`、`trigger_msg_id`、`turns`、`edges` |
| 读取当前会话的运行记录 | `GET /rooms/{id}/runs` | `{runs: [...]}` |
| 阅读产物 | `GET /rooms/{id}/runs/{run}/turns/{turn}/artifact`。用 `path` 指定相对路径。省略时读取本轮首个已登记交付。 | `{content: "..."}` |
| 设置主持人 | `PATCH /rooms/{id}/orchestration`，字段为 `host_agent_id`、`always_use_host` | 房间 |
| 重置房间会话 | `POST /rooms/{id}/new-session`，传入当前 `session_id` | 绑定新会话的房间 |

新会话的提交可带 `delivery_mode`（`auto`、`chat` 或 `files`）与 `outputs`。每个输出包含成员目录内的文件名 `path` 及 `format`（`stage-markdown`、`json` 或 `raw`）。成员按原生会话排队，不同成员可在同一项目中并行工作。

完成的 Turn 用 `deliveries` 返回已登记文件的路径、摘要与字节数。普通聊天中新建并在最终回复明确报告的阶段 Markdown 或 JSON 可登记。若聊天中的可选文件核验失败，`reported_files` 返回这条路径及 `error`。历史回合中 `reported_files` 内没有 `error` 的路径可传给阅读产物接口，预览磁盘上的当前文件。已有交付记录的文件仍按摘要校验。

| 会话文件与交互 | 请求 |
| --- | --- |
| 读取共享记忆 | `GET /rooms/{id}/sessions/{session}/memory`。返回 `{entries: [...]}`，每项含 `id`、`version`、`timestamp`、`agent`、`content`。 |
| 追加共享记忆 | `POST /rooms/{id}/sessions/{session}/memory`。传 `request_id`、`content`，保存已完成成员回复时加 `source_message_id`。返回条目。 |
| 编辑共享记忆 | `PATCH /rooms/{id}/sessions/{session}/memory/{entry}`。传操作 UUID `request_id`、`expected_version`、`content`。 |
| 删除共享记忆 | `DELETE /rooms/{id}/sessions/{session}/memory/{entry}`。传 JSON 请求体，字段为操作 UUID `request_id` 和 `expected_version`。 |
| 查看原生待处理请求 | `GET /rooms/{id}/native-interactions` |
| 答复指定请求 | `POST /rooms/{id}/native-interactions/{interaction}/answer`，按请求类型传 `outcome` 或 `answers`。 |

编辑和删除返回 `{id,version,digest,status}`，其中 `status` 为 `edited` 或 `deleted`。以相同操作标识和请求内容重试可取回同一回执。版本过期或操作标识被不同请求复用时返回 HTTP 409。

建图提交后，`run.created` 事件的 `run` 字段携带完整拓扑。随后 `turn.updated` 事件的 `turn` 字段携带轮次身份、状态、错误和起止时间。依赖边用 `from_turn_id`、`to_turn_id` 表示。失败或取消会将尚未开始的下游标为 `skipped`，`blocked_by` 指向引发跳过的轮次。重新连接时可读取会话的 Run 列表。

消息查询返回 `seq > after_seq`，包含 `queued` 和 `streaming`。轮次结束或被上游阻断时，对应回复保留同一 ID 并取得新的提交序号。客户端按 ID 合并并按序号排序。服务重启后，已认领排队或正在执行的轮次标为失败，依赖它们的待执行轮次标为跳过。其余满足依赖的待执行轮次继续派发。

停止请求在终态提交前被接受时，该轮记录为取消。若该轮已开始提交终态，`stop-turn` 返回 `409/10007`，不会假报取消成功；房间 `cancel` 仍会尝试停止其他成员，再报告提交冲突。关闭服务会等待已开始的终态写入，写入失败仍报告错误。

开启新会话时，服务持有该 Agent 的串行门，冻结已提交消息 cutoff，调用只读摘要生成器，再原子写入检查点并清空当前 `provider_session_id`。下一轮创建新 Session，发送本次用户正文。显式交接生成的摘要可从本接口返回的 checkpoint 读取。摘要失败、取消或并发状态校验失败时不清空旧 Session、不重置游标。其他 Agent 可以继续提交消息。

### 16.4 聊天室数据模型

所有时间为 RFC 3339 字符串。字段名使用 snake_case，`trace_steps`、`touched_files`、冲突对象直接解码为数组／对象，不暴露数据库的 `_json` 字符串列。

| 模型 | 字段 |
| --- | --- |
| `Project` | `id,name,root_path,is_git_repo,git_branch,budget_limit_usd,created_at,updated_at` |
| `Room` | `id,project_id,title,active_session_id,host_agent_id,host_provider_session_id,always_use_host,next_seq,created_at,updated_at` |
| `RoomSummary` | `Room` 字段加 `member_agent_types`。成员按 `display_order,id` 排序，同类成员保留重复项，空房间返回 `[]`。 |
| `RoomAgent` | `id,room_id,agent_type,display_name,model_name,provider_session_id,native_storage_hint,active_checkpoint_id,last_synced_seq,last_cumulative_input_tokens,last_cumulative_output_tokens,turn_status,active_pid,context_limit_tokens,last_context_tokens,context_occupancy_status,last_error,updated_at` |
| `RoomMessage` | `id,room_id,seq,sender_kind,sender_agent_id,reply_to_message_id?,content_markdown,trace_steps,touched_files,conflict_alert,git_diff_stat,status,created_at` |
| `ConsensusItem` | `id,project_id,category,title,content,source_message_id,pinned,revision,updated_at` |
| `RolloverCheckpoint` | `id,room_agent_id,previous_session_id,covered_through_seq,summary_markdown,created_at` |
| `GitDiff` | `is_git_repo:boolean,branch:string,diff:string,status?:string[],stat?:string,truncated?:boolean`；普通目录返回 `{ "is_git_repo": false, "branch": "", "diff": "" }` |

`RoomAgent` 另含 `reasoning_effort`、`fast_mode`、`display_order`。成员的 `turn_status` 从当前会话的轮次推导，取值为 `idle`、`running` 或 `error`。消息 `status` 为 `queued`、`streaming`、`completed`、`failed`、`cancelled` 或 `skipped`。`context_occupancy_status` 为 `exact` 或 `unknown`，未知时不能拿累计 Token 推导占用率。`ConsensusItem.category` 为 `goal/decision/constraint/file_change`，修改时必须携带当前 `revision`。

`ws_path` 是本机 WebSocket 路径，连接时必须来自允许的 UI Origin，并在 30 秒内使用一次性票据。输入和输出使用二进制帧；发送 JSON `{type:"resize",cols,rows}` 改变尺寸，服务端以 `exited` 或 `error` 报告结果。原生终端要求当前安装支持共享 TUI 且成员已绑定 Session，执行中也可接入。各窗格有独立票据和连接，断开后执行继续。首次绑定前或驱动仅提供记录时，界面通过消息和 SSE 展示当前步骤。

`trace_steps` 的每项包含 `type`，可选 `provider_session_id,text,capability_kind,name,touched_files,usage_kind,native_storage_hint,error,raw_json`；`type` 为 `session_started/text_delta/tool_step/raw_usage/completed/failed/cancelled`。在线事件可以附原生协议对象。等待用户操作、中断、限制和未确认终态可分别收到 `waiting_for_input`、`interrupted`、`limit_reached`、`unconfirmed`。新会话的原始协议对象和正文只在即时流及有界内存缓存中可用。

适配器发送保留类型 `context_synced` 会收到协议错误。新原生会话首次同时接收目录与模板说明。同一原生会话的续轮传当轮正文和本轮涉及的文件路径。

`conflict_alert` 为 `null` 或 `{files:string[],room_agent_ids:string[],message_ids?:string[],message,detected_at}`。文件重叠来自已观测工具路径，只是提醒；Git Diff 反映整个项目，不能据此把所有修改归因于某个 Agent。

### 16.5 本机 CLI 发现与后台服务

版本查询只读取发布元数据。Codex、Claude Code、DeepSeek Harness 使用官方 npm 软件包的 latest 渠道，Antigravity 使用本机平台对应的官方 CLI 清单。查询成功时 `status` 取 `available`（有新版）、`current`（版本相同）、`ahead`（本机较新）、`version_unknown`（本机版本无法识别）或 `source_unknown`（无可信发布源）。未扫描到 CLI 返回 404，发布源网络或格式错误返回 502。若本机刚升级，先刷新目录以重新取得本机版本。

`GET /agents/catalog` 读取服务启动或最近成功刷新得到的不可变快照。每条 `CatalogEntry` 包含 `agent_type`（严格 kebab-case）、`display_name`、`source`（`builtin | bundled | user | env`）、`plugin_version`、`plugin_path`、`protocol`（`builtin | suxuan.adapter.v1`）、`capabilities`（`studio_chat` / `read_only` / `native_tui` / `hub_task` / `project_register` / `list_models`）、`available`、`native_tui`、`hub_available`、`executable`、`version`、`visibility_boundary` 与 `diagnostic`；顶层同时返回生效的受信任插件目录 `adapter_dirs` 与清单扫描错误 `diagnostics`。`GET /usage/overview` 返回的 `agents[]` 包含 `display_name` 与 `installed` 字段，已卸载插件保留历史用量并回退展示 `agent_type`。

`CatalogEntry` 包含 `agent_type,display_name,available,hub_available,native_tui,executable,version,install_hint,native_storage_hint,visibility_boundary,desktop_app_available,diagnostic`。`available` 表示 Studio 对话能力，`hub_available` 表示 Hub 协议能力，`native_tui` 表示共享原生终端能力。版本与协议探测独立于模型认证。

Studio 使用服务环境中发现的活动安装路径。建房、添加成员和修改成员设置均按驱动的能力校验型号、推理档位与极速模式。内置驱动可离线保存自定义型号，外部插件可在模型目录中禁止自定义型号。留空时沿用 CLI 的模型设置。

`BackgroundService` 包含 `id,name,command,args,working_dir,port_hint,status,pid,pgid,started_at,last_error,updated_at`，`status` 为 `stopped/starting/running/stopping/crashed`。停止、重启和删除由 Studio 所拥有的进程树完成；不会因为历史 PID 相同而认领无关进程。

`DiscoveredProcess` 包含 `pid,parent_pid,name,executable,script_path?,arguments,arguments_known,arguments_error?,started_at,identity,can_terminate,protection_reason?,ports,ports_known,port_error?,runtime_seconds`。参数或端口不可取得时，通过 `*_known` 与错误字段表达。终止请求须携带本次扫描的短期 `identity`，明确 `confirmed:true`；服务再次校验身份和进程组。受保护进程不可终止，Windows 外部进程只读。

### 16.6 用量、能力与配额

`AgentSummary` 字段：

| 字段 | 语义 |
| --- | --- |
| `agent_type` | 用量归属的内置驱动或插件 ID。已卸载的插件仍可能有历史用量 |
| `uncached_input_tokens,cached_input_tokens,cache_write_tokens,output_tokens,reasoning_tokens` | 已归一化累计计数 |
| `total_input_tokens,total_tokens` | 当前汇总为普通输入＋缓存读取；总 Token 再加输出，reasoning 不重复加算 |
| `cache_hit_rate` | 缓存读取／总输入，范围 `0..1`，无输入时为 `null` |
| `requests` | 入账的 usage 记录数，按来源粒度解释，不能等同所有底层模型请求数 |
| `estimated_cost_usd,ttft_ms,latency_ms,tps` | 可空数值；不可取得时为 `null` |
| `context` | `{status,tokens,limit_tokens,percent}`；当前汇总为 `unknown`，其余为 `null` |
| `breakdown` | `{category,tokens}` 数组；没有分类 Token 依据时 `tokens:null` |
| `quota_pools` | 下述配额快照数组 |
| `data_source,usage_granularity,diagnostic` | 来源、粒度和采集诊断；当前来源 `cli_stream` |

OpenAI／Codex 和 DeepSeek 输入计数已经包含缓存命中，缓存不能再次相加。Antigravity 的 `result` 是会话累计计数，普通输入与 `cache_read_tokens` 互斥：两者分别减去上轮原生累计值，再合成总输入；`step_reported` 只作过程信息，不能再计一次。累计计数下降会报告错误；稳定事件身份的重放幂等；同轮中没有身份且内容相同的独立usage／工具调用仍分别计数。该 Antigravity 缓存口径来自真实三轮结果回归。缓存写入计入总输入、总Token及缓存命中率分母；混合数据粒度标记`mixed`。上述累计汇总不能证明单次请求有某个上下文占用百分比。

`breakdown.category` 为 `system_prompt,builtin_tools,mcp_tools,skills,user_rules,user_messages,assistant_messages,tool_results,subagent_messages,checkpoints`。未知分类占用不会按比例分配。

能力过滤 `kind` 只接受 `tool/mcp/skill/rule`。`CapabilityUsageItem` 包含 `id,agent_type,room_agent_id,capability_kind,server_or_namespace,name,call_count,duration_ms,estimated_tokens,estimated_tokens_known,created_at`。未取得可靠 Token 估算时 `estimated_tokens_known:false`，此时不能把数值 `0` 展示为已知零消耗。

配额快照包含 `id,provider,pool_name,remaining_percent,reset_at,stale,source_note,observed_at`。当前仅由显式本机只读 `SUXUAN_STUDIO_QUOTA_FILE` 提供，不调用厂商订阅配额接口。每 30 秒或 `POST /usage/refresh` 读取；失败或缺少旧池时保留旧快照并标记 `stale`。文件未配置会产生来源诊断。格式见[开发快速开始](quick-start.md#10-本机只读配额文件)。

### 16.7 Studio SSE

使用带 Bearer 的 fetch 流连接 `/events`；原生 `EventSource` 无法直接设置 Authorization。服务立即发送注释 heartbeat，之后每 15 秒保活。每个通知含 `id`、`event` 和 JSON `data`。

通知对象包含 `id,type,project_id,room_id,session_id?,room_agent_id?,run?,turn?,message?,agent?,conflict?,stream_event?,service?,occurred_at`。`run.created` 携带新图，`turn.updated` 携带轮次。其他通知包括 `message.created`、`message.updated`、`agent.updated`、`conflict.detected`、`telemetry.error` 和 `background_service.updated`。消费端也应处理 `stream_reset`。

Studio SSE 不提供持久事件历史或 `Last-Event-ID` 重放。断线重连、服务重启或收到 `stream_reset` 时，重新读取项目、房间、Run、消息和服务快照。按 Run ID、Turn ID 和消息 ID 合并。Studio 退出时会取消流和未完成请求。
