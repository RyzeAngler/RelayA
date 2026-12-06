---
doc_type: public
title: "CLI Adapter 插件开发与接入规范"
audience: developer
last_verified_at: 2026-12-04
source_of_truth:
  - "src/backend/studio/domain/agentruntime/adapter.go"
  - "src/backend/studio/infrastructure/outbound/adapters/"
  - "plugins/adapters/suxuan-adapter-reference/"
---

# CLI Adapter 插件开发与接入规范

Suxuan（素弦）定位为**纯工程化的本机多 Agent 通道与数据交接工具**。Suxuan 本身不托管任何 Agent 账号、不保存 API Key 或 OAuth 凭据，也不直接调用模型接口；所有模型能力与鉴权均由用户本机已安装、已登录的 CLI 工具自行维护。

除了内置的 4 个适配器（`codex`、`antigravity`、`deepseek-harness`、`claude`），任何本地 CLI 工具都可以通过标准清单 `suxuan-adapter.json` 与 `suxuan.adapter.v1`（stdio NDJSON）协议接入 Suxuan Studio。

## 1. 适用读者与前置条件

- 面向需要将第三方或自定义本机 CLI 工具接入 Suxuan 多 Agent 工作台的开发者。
- 插件入口必须是一个本机可直接执行的文件（例如带可执行权限的 Node.js / Python / Shell 脚本或原生二进制）。
- 协议为纯本机标准输入输出（`stdin` / `stdout`）单次请求模式，不要求插件监听网络端口或读取 Suxuan 数据库。

## 2. 受信任插件目录与发现规则

Suxuan 只扫描受信任目录下的直接一级子目录，**不会**递归扫描任意目录或 `PATH`：

1. **随包目录（`bundled`）**：Desktop 资源目录下的 `adapters/`（生产包默认为空，不自动安装参考插件）。
2. **用户插件目录（`user`）**：`{UserDataDir}/adapters/`。在此目录安装插件后，到「智能体」页点击「重新扫描」。
3. **环境变量目录（`env`）**：可选 `SUXUAN_ADAPTER_DIRS`（使用操作系统路径分隔符分隔，仅接受绝对路径）。

每个插件必须遵循严格目录结构：

```text
<adapter-dir>/
└── <adapter-id>/
    ├── suxuan-adapter.json
    └── <relative-entrypoint>
```

加载与安全约束：

- **规范 ID**：`id` 必须匹配 `^[a-z][a-z0-9]*(?:-[a-z0-9]+)*$`，长度 `2–48`，且**必须与插件子目录名完全一致**。
- **禁止冲突**：不得复用内置 ID（`codex`、`antigravity`、`deepseek-harness`、`claude`）；同级目录出现重复 ID 时拒绝静默覆盖并记录诊断。
- **入口隔离**：`entrypoint` 必须是相对路径，经 `filepath.EvalSymlinks` 解析后仍须位于该插件目录内部，且为常规可执行文件（禁止 `../` 穿越或符号链接逃逸）。
- **管理凭据剥离**：Suxuan 启动任何适配器进程前都会剥离 `SUXUAN_API_TOKEN`、`SUXUAN_STUDIO_API_TOKEN` 等管理环境变量。
- **单插件故障隔离**：清单无效、入口缺失或探针超时的插件只会被标记为不可用并输出诊断，不影响其他健康适配器与主服务。

## 3. 插件清单规范 (`suxuan-adapter.json`)

```json
{
  "schema_version": 1,
  "id": "reference-adapter",
  "display_name": "Suxuan Reference Adapter",
  "version": "1.0.0",
  "description": "Offline protocol example: inspect the working directory and echo the prompt without calling a model.",
  "protocol": "suxuan.adapter.v1",
  "entrypoint": "bin/suxuan-adapter-reference",
  "capabilities": {
    "studio_chat": true,
    "read_only": true,
    "native_tui": false,
    "hub_task": false,
    "project_register": true,
    "list_models": true
  },
  "cli": {
    "default_executables": ["node"],
    "env_override": "SUXUAN_ADAPTER_REFERENCE_ADAPTER_PATH",
    "native_storage_hint": "",
    "visibility_boundary": "本地回显；仅检查工作目录，不读取文件内容、账户或密钥，也不连接网络。"
  }
}
```

| 字段 | 必填 | 说明 |
| --- | --- | --- |
| `schema_version` | 是 | 固定为 `1` |
| `id` | 是 | 严格 kebab-case，与目录名完全一致 |
| `display_name` | 是 | 界面展示名称 |
| `version` | 是 | 插件版本号 |
| `protocol` | 是 | 固定为 `"suxuan.adapter.v1"` |
| `entrypoint` | 是 | 相对插件目录的可执行文件路径 |
| `capabilities` | 是 | 声明支持的能力开关（`studio_chat`、`read_only`、`native_tui`、`hub_task`、`project_register`、`list_models`） |
| `cli` | 是 | CLI 探测提示、`env_override`、`native_storage_hint` 与 `visibility_boundary` 说明 |

插件能在原生 CLI 层限制文件写入时，可在 manifest 和探测结果中声明 `read_only: true`。Studio 主持人在独立的路由会话中请求该能力。原生会话轮换时，Studio 按当前驱动声明的能力请求交接摘要。Run 中执行任务的成员使用适配器的常规执行权限。

## 4. `suxuan.adapter.v1` 协议说明

Suxuan 每次调用插件都会启动独立子进程，向 `stdin` 写入单条 JSON 请求并关闭 `stdin`，然后按行读取 `stdout` 的 NDJSON 事件帧。

### 4.1 操作与超时限制

| `op` | 宿主超时 | 请求字段 | 期望响应帧 `type` |
| --- | --- | --- | --- |
| `probe` | `8s` | `protocol`、`op`、`env_hint_path` | `probe_result`（含 `available`、`executable`、`version`、`capabilities`、`diagnostic`） |
| `prepare_project` | `10s` | `protocol`、`op`、`working_dir` | `project_sync`（含 `status`、`target`、`diagnostic`） |
| `list_models` | `8s` | `protocol`、`op` | `model_catalog`（含 `models`、`default_model`、`reasoning_efforts`、`supports_fast_mode`、`custom_allowed`、`diagnostic`） |
| `run_turn` | 随轮次生命周期 | `protocol`、`op`、`request`（含 `room_agent_id`、`working_dir`、`prompt`、`provider_session_id`、`model`、`reasoning_effort`、`fast_mode`） | 见下表事件流 |
| `resolve_terminal` | `5s` | `protocol`、`op`、`working_dir`、`provider_session_id` | 仅声明 `native_tui: true` 时调用，返回终端启动命令规格（禁止覆盖 `PATH` 或注入管理凭据） |

### 4.2 `run_turn` 事件流与终止语义

- 合法事件类型：`session_started`、`text_delta`、`tool_step`、`raw_usage`、`completed`、`failed`、`cancelled`。
- **必须先建立会话再完成**：未发射有效 `provider_session_id` 或缺少终态帧（`completed` / `failed` / `cancelled`）的轮次会被宿主显式判为失败。
- **禁止伪造内部事件**：`context_synced` 是保留类型，插件发出该事件会收到协议错误。
- **有界输出保护**：单行 NDJSON 上限 `4 MiB`；`stderr` 仅保留尾部 `16 KiB`。
- **取消与进程树回收**：用户取消轮次时，宿主向独立进程组发送终止信号并由 `proctree` 彻底回收全部派生子进程；插件应捕获 `SIGTERM` / `SIGINT`，可选输出 `cancelled` 帧后退出。

## 5. 官方参考实现

仓库内置离线参考插件 [plugins/adapters/suxuan-adapter-reference/](../../plugins/adapters/suxuan-adapter-reference/)：

- 清单：[suxuan-adapter.json](../../plugins/adapters/suxuan-adapter-reference/suxuan-adapter.json)
- 入口：[bin/suxuan-adapter-reference](../../plugins/adapters/suxuan-adapter-reference/bin/suxuan-adapter-reference)

参考插件不连接网络、不需要登录态或模型 API，仅校验工作目录并回显输入消息，可直接复制到 `{UserDataDir}/adapters/reference-adapter/` 后在「智能体」页点击 **重新扫描** 验证端到端接入。

## 6. 常见问题与排障

- **点击「重新扫描」后未出现插件**：确认子目录名与 `suxuan-adapter.json` 中的 `id` 完全一致，通过带 Studio Bearer 的 `GET /api/studio/v1/agents/catalog` 查看响应 `data.diagnostics` 中的扫描错误。
- **插件显示「不可用」**：在同一接口的 `data.agents` 中按 `agent_type` 找到该条目，读取 `diagnostic`。确认 `entrypoint` 具备可执行权限（`chmod +x`）、且 `probe` 在 8 秒内返回了合法 `probe_result` JSON。
- **模型或推理选项被拒绝**：检查 `list_models` 返回的 `model_catalog`。建房、添加成员和修改成员时，即使只指定模型名称，也会校验插件允许的型号。使用插件声明的模型和推理等级。允许自定义模型的插件应声明 `custom_allowed: true`。
