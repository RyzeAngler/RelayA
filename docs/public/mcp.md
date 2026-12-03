---
doc_type: public
title: "Suxuan MCP 使用指南"
audience: user
last_verified_at: 2026-12-02
source_of_truth:
  - "src/backend/cmd/suxuan-mcp/"
  - "src/backend/cmd/suxuan-studio-mcp/"
  - "src/backend/studio/mcpserver/"
---

# Suxuan MCP 使用指南

我们通过本机 `stdio` 服务器接入 MCP：Codex 或 Claude 启动 `suxuan-mcp`，`suxuan-mcp` 再通过平台私有 Local IPC 调用正在运行的 `suxuan-hub`。

本机工作台另有独立的 `suxuan-studio-mcp`，只读项目共识、聊天室消息和 Git Diff，配置见[第 7 节](#7-studio-只读-mcp)。下方第 1–6 节介绍跨设备任务使用的 Hub MCP。

```text
Codex / Claude → stdio → suxuan-mcp → Local IPC → suxuan-hub
```

运行约束：

- `suxuan-mcp` 不提供 HTTP 接口；
- `suxuan-mcp` 不作为独立后台服务常驻运行；
- MCP Client 配置的 `command` 指向安装包内的可执行文件；
- Suxuan Desktop 启动本机 `suxuan-hub`，MCP Client 启动前先运行 Desktop。

## 1. 找到安装包内的 suxuan-mcp

macOS：

```text
/Applications/Suxuan.app/Contents/Resources/suxuan-mcp/suxuan-mcp
```

Windows：

```text
<Suxuan 安装目录>\resources\suxuan-mcp\suxuan-mcp.exe
```

Windows 的实际安装目录取决于安装向导的选择；在 Suxuan 安装目录中找到 `resources\suxuan-mcp\suxuan-mcp.exe` 即可。

源码开发时，路径是：

```text
bin/suxuan-mcp
```

开发二进制需要显式连接开发环境的 socket，例如：

```json
{
  "mcpServers": {
    "suxuan": {
      "command": "/绝对路径/Suxuan/bin/suxuan-mcp",
      "args": ["-ipc", "/绝对路径/Suxuan/var/hub.sock"]
    }
  }
}
```

安装包版本默认使用当前用户的 Suxuan 数据目录，通常不设置 `-ipc` 参数：macOS 使用用户数据目录中的 Unix socket，Windows 使用只允许当前用户的 Named Pipe。环境变量 `SUXUAN_IPC` 只用于显式指定本机 IPC 端点，不存在 TCP fallback。

## 2. 安装 Codex 插件

在 Suxuan Desktop 原生菜单选择 **Suxuan → 安装 Suxuan 到 Codex…**，一次安装协作 Skill 和本机 MCP。安装支持 Codex CLI 0.154.0 或更高版本，菜单操作完成后重启或重新加载对应配置的 Codex。

安装器通过登录 shell 的 PATH 定位 Codex，并在结果窗口显示实际二进制和配置目录。旧独立 Suxuan MCP 注册或同名未知 marketplace 会显示冲突和恢复步骤。安装只在用户主动选择菜单后执行。

源码开发、Windows 平台包、隔离配置和升级卸载步骤见 [Codex 插件说明](../../plugins/suxuan-codex/README.md)。插件内 bridge 与 Hub 会检查本地接口版本，版本不匹配时更新两者后重试。

自动回传取决于任务返回的 `return_delivery` 和本机已验证宿主配置。当前 Unix 实验适配器需要明确的原宿主 endpoint 和原会话白名单，Windows 使用查询模式。普通插件安装完成后，可通过 `team_task_wait` 和 `team_task` 取回结果。

### 旧版独立 MCP 配置

Codex CLI 支持 `codex mcp` 命令时，使用命令注册本机 stdio 服务：

macOS：

```bash
codex mcp add suxuan -- \
  /Applications/Suxuan.app/Contents/Resources/suxuan-mcp/suxuan-mcp
codex mcp list
```

Windows PowerShell：

```powershell
codex mcp add suxuan -- `
  "C:\path\to\Suxuan\resources\suxuan-mcp\suxuan-mcp.exe"
codex mcp list
```

Codex 版本不支持该命令时，将下面的配置加入 Codex 使用的 MCP 配置文件。路径替换为本机绝对路径：

```toml
[mcp_servers.suxuan]
command = "/Applications/Suxuan.app/Contents/Resources/suxuan-mcp/suxuan-mcp"
args = []
```

配置完成后重启 Codex。使用 `codex mcp get suxuan` 或客户端 MCP 列表确认服务已注册。

## 3. 配置 Claude Code

Claude Code 支持通过 CLI 注册本机 stdio MCP 服务：

macOS：

```bash
claude mcp add suxuan --scope user -- \
  /Applications/Suxuan.app/Contents/Resources/suxuan-mcp/suxuan-mcp
claude mcp list
```

Windows PowerShell：

```powershell
claude mcp add suxuan --scope user -- `
  "C:\path\to\Suxuan\resources\suxuan-mcp\suxuan-mcp.exe"
claude mcp list
```

也可以使用 Claude Desktop 或其他支持标准 JSON 的 MCP Client：

```json
{
  "mcpServers": {
    "suxuan": {
      "command": "/Applications/Suxuan.app/Contents/Resources/suxuan-mcp/suxuan-mcp",
      "args": []
    }
  }
}
```

添加后重启客户端，在客户端 MCP 状态页确认 `suxuan` 已连接。Claude Code 的本机 MCP 配置格式和命令以当前版本的 [Anthropic MCP 文档](https://docs.anthropic.com/en/docs/claude-code/mcp) 为准。

## 4. Suxuan 提供的工具

| 工具 | 用途 |
| --- | --- |
| `team_profile` | 查看本机 Suxuan、用户和设备身份 |
| `team_members` | 查看已发现的成员、在线状态和是否可接收任务 |
| `team_agents` | 查看本机已检测到的 Codex/Claude Agent |
| `team_delegate` | 创建发给另一位成员的单人任务 |
| `team_tasks` | 分页查看 `inbox` 或 `sent` 任务 |
| `team_task` | 查看一条任务的详情、状态和结果 |
| `team_task_wait` | 在限定时间内等待任务进入终态 |
| `team_task_cancel` | 取消本机发起的任务 |
| `team_result_fetch` | 把可见任务的已校验结果文件导出到 Hub 缓存并返回本机路径 |
| `team_result_ack` | 成功读取终态结果与所需文件后，确认原会话已消费指定通知和结果版本 |

Suxuan 不通过 MCP 暴露 SQLite、局域网连接管理、任意命令执行或 Provider 进程控制。接收任务、选择执行 Agent 和启动本机 Agent 由接收方 Desktop 完成。

## 5. 发起任务的推荐顺序

Agent 按照下面的顺序使用工具：

1. `team_profile`：确认本机 Hub 正常。
2. `team_members`：查询目标成员的 `person_id`，任务目标使用该 ID。
3. `team_delegate`：使用稳定 `idempotency_key` 创建任务，保存返回的 `task_id`；丢失响应时用同一参数和同一键恢复。
4. 检查 `return_delivery`；查询模式可按 task ID 取回结果。
5. 用户要求等待时使用 `team_task_wait`，超时后继续查询已有任务。
6. `team_task`：需要时查看完整任务和结果。

一个最小任务参数示例：

```json
{
  "target_person_id": "person-id-from-team-members",
  "idempotency_key": "unique-stable-key-for-this-handoff",
  "title": "检查构建状态",
  "description": "在目标项目中运行测试，仅报告失败项，不修改文件。",
  "expected_output": "返回测试命令、失败摘要和处理建议。"
}
```

可选的路由约束使用以下字段：

```json
{
  "preferred_provider": "codex",
  "preferred_agent_id": "agent-id-from-team-agents"
}
```

`preferred_provider` 只接受对外 Provider 名称 `codex` 或 `claude`；`preferred_agent_id` 必须是目标成员当前可接收任务的精确 Agent ID。提供任一约束后，Suxuan 必须找到同时满足约束的在线目标，否则任务创建失败，不会静默改派到其他 Provider 或 Agent。未提供约束时，Hub 按当前在线且具备 `start` 能力的 Agent 选择路由。

`team_agents` 列出本机 Agent。指定远端 `preferred_agent_id` 需要已知属于目标成员的精确 ID。

读取终态结果及原请求所需文件成功后，检查 `return_delivery.can_acknowledge`。该值为 `true` 时，使用返回的 `terminal_revision`、`notification_id` 和 `task_id` 调用 `team_result_ack`。查询工具返回结果与确认消费分别执行，工具响应丢失后仍可恢复通知。

需要发送文件时，使用 `context_items` 引用本机允许发送的文件；Suxuan 先登记、传输并校验文件。接收方选择本机项目目录和智能体，待文件就绪后点击「接受并执行」；密码、API Token 和私钥禁止作为任务输入发送。

## 6. MCP 调用失败时先检查什么

按顺序检查：

1. Suxuan Desktop 是否正在运行。
2. `command` 是否指向安装包内真实存在的 `suxuan-mcp`。
3. `suxuan-mcp` 是否有执行权限。
4. 客户端是否已重启并加载新配置。
5. `team_profile` 是否能够返回结果。
6. 如果能连接但找不到对方，检查两台 Suxuan 的共享口令、防火墙和局域网。

更完整的错误处理见 [故障排查](troubleshooting.md)。

## 7. Studio 只读 MCP

```text
MCP Client → stdio → suxuan-studio-mcp → Studio Local IPC → 应用层只读服务
```

Studio MCP 与 Hub MCP 使用不同进程和 IPC 端点。它不访问 SQLite，不启动模型，不修改共识，不提供后台进程控制。现有 Suxuan Codex 插件安装的是 Hub MCP；使用以下工具时需单独注册 `suxuan-studio`。

### 可执行文件和连接端点

| 环境 | 可执行文件 |
| --- | --- |
| macOS 安装包 | `/Applications/Suxuan.app/Contents/Resources/suxuan-studio/suxuan-studio-mcp` |
| Windows 安装包 | `<安装目录>\resources\suxuan-studio\suxuan-studio-mcp.exe` |
| 源码构建 | `bin/suxuan-studio-mcp` |

启动前先运行 Suxuan Desktop 或开发 Studio。`suxuan-studio-mcp` 必须通过 `-ipc` 或 `SUXUAN_STUDIO_IPC` 显式提供绝对私有端点：macOS/Linux 为 Unix socket，Windows 为 `\\.\pipe\...` Named Pipe；不支持 TCP 地址。

macOS 安装包的配置示例：

```bash
codex mcp add suxuan-studio -- \
  /Applications/Suxuan.app/Contents/Resources/suxuan-studio/suxuan-studio-mcp \
  -ipc "$HOME/Library/Application Support/Suxuan/data/studio.sock"
```

通用 JSON 配置示例，替换两处绝对路径：

```json
{
  "mcpServers": {
    "suxuan-studio": {
      "command": "/absolute/path/Suxuan/bin/suxuan-studio-mcp",
      "args": ["-ipc", "/absolute/path/Suxuan/var/studio.sock"]
    }
  }
}
```

开发可用 `make studio` 启动 Studio，`make studio-mcp` 启动指向开发 socket 的 stdio 桥。stdout 只用于 MCP 协议，错误写入 stderr；不要把它作为 HTTP 服务调用。

### 工具契约

| 工具 | 参数 | 返回 |
| --- | --- | --- |
| `studio_read_consensus` | `project_id` | `{items: ConsensusItem[]}` |
| `studio_read_messages` | `room_id`，可选非负 `after_seq`，默认 `0` | `{items: RoomMessage[], after_seq}`；`after_seq` 回显请求值 |
| `studio_read_git_diff` | `project_id` | `{status: string[], stat, diff, truncated}` |

三个工具均声明只读、幂等。项目和房间须已在 Studio 中登记，ID 可从[Studio REST](desktop-rest-api.md#16-studio-api)取得。消息只包含 `seq > after_seq` 的已提交记录，排除 streaming 占位；用返回消息的最大 `seq` 作为下一次游标，按消息 ID 合并。较慢回答在完成时会获得新序号，因此不会因早先占位的旧序号而丢失。

Git Diff 包含项目的暂存与未暂存变化；超长输出通过 `truncated` 标记。该变化属于整个项目，不保证全部由某个 Agent 产生。

连接失败时先核对 Studio 是否已启动、绝对 IPC 端点是否匹配，以及桥和后端是否来自同一构建。Studio MCP 不使用 Hub 的 socket，也不使用 REST Bearer Token。
