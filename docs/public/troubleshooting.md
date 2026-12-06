---
doc_type: public
title: "故障排查"
audience: user
last_verified_at: 2026-12-06
---

# 故障排查

我们按 Desktop 启动、局域网发现、MCP 连接、Agent 检测和任务投递/执行划分问题。数据库不作为首要排查手段；常见原因是口令、路径、防火墙或进程状态。

## 快速判断

| 现象 | 优先检查 |
| --- | --- |
| Desktop 打不开 | 安装包完整性、系统安全提示、本机服务是否提前退出 |
| 页面显示接口不可用 | Suxuan是否正在运行、页面对应的Hub或Studio是否健康 |
| 看不到另一台电脑 | 口令、局域网、防火墙、组播 |
| MCP disconnected | `suxuan-mcp` 路径、客户端配置、Desktop 是否启动 |
| Codex/Claude 不可用 | CLI 安装、登录、PATH 和 Agent 检测 |
| 任务一直待接受 | 接收方 Desktop、Inbox、目标节点在线状态 |
| 任务执行失败 | 接收方 Agent、工作目录、输入文件和任务结果 |

## 1. Desktop 启动失败

### 提示“Suxuan 服务提前退出”且包含`incompatible sqlite schema`或`incompatible studio sqlite schema`

Hub 检查必需的表和列，Studio 还核对表的完整定义和索引。遇到已支持的旧结构时，Studio 会先备份数据库，再在启动时自动升级一次。项目、会话、聊天和用量在新版继续可用。从共享记忆仅支持添加的上一版升级时，已有条目可以在会话配置中编辑和删除。从 `9364bde` 升级时，暂停的旧执行保存在备份中。备份位于数据目录中的 `studio-upgrade-*/studio-before-upgrade.db`。

如果启动仍提示结构不兼容，先查看诊断里提到的数据结构、升级阶段或备份路径。

1. 完全退出 Suxuan。桌面安装默认把数据库放在 macOS 的 `~/Library/Application Support/Suxuan/data/` 或 Windows 的 `%APPDATA%\Suxuan\data\`。自定义启动时以服务的 `-db` 路径为准。
2. 备份整个数据目录，包括已有的 `-wal`、`-shm` 旁文件。如果要查阅以前的项目和聊天，保留这份备份，使用匹配旧结构的版本打开其副本。
3. 如需使用当前版本，将报错服务的数据库及其同名旁文件一起移到单独的保留目录，再启动 Suxuan。例如仅 Studio 报错时移动 `studio.db` 及已有的 `studio.db-wal`、`studio.db-shm`。Studio 会新建空库，Hub 可继续使用原库。

### 安装包提示找不到服务文件

这通常表示安装包不完整或被安全软件隔离。重新下载并校验安装包，完整卸载后重新安装。源码目录中的单个 `suxuan-hub` 文件不用于替换安装目录文件。

### macOS 阻止打开

在“系统设置 → 隐私与安全性”允许打开 Suxuan。未签名包在正式签名配置完成前可能出现此提示。

### Windows 安装后无法启动

检查 Windows Defender 或企业安全软件的隔离记录。必要时重新安装到当前系统用户具有读写权限的目录，并检查安装目录下的 `resources\suxuan-hub\suxuan-hub.exe`与`resources\suxuan-studio\suxuan-studio.exe`。

## 2. 页面显示“接口不可用”

安装包模式下先完全退出并重新启动 Suxuan。源码模式下按页面检查Hub或Studio终端。Hub健康检查无需Bearer：

```bash
curl --fail http://127.0.0.1:9090/api/v1/health
```

如果健康检查失败：

1. 看 Hub 终端是否有数据库、Local IPC 或端口错误；
2. 检查 `127.0.0.1:9090` 是否被其他进程占用；
3. 确认数据库目录和 socket 所在目录可写；
4. 停止旧的 Hub 后再启动一次。

Studio健康检查需要独立Bearer；使用开发终端中配置的`SUXUAN_STUDIO_API_TOKEN`，不要复制HubToken。某一服务失败可到「设置 → 本地服务」查看状态并重启。

源码开发时修改 HTTP 端口需同步修改 Vite proxy。安装包使用动态回环端口，开发环境的 `9090` 不复制到安装包配置。

## 3. 两台电脑互相发现不了

两台电脑必须同时满足：

- 在同一个可互通的局域网；
- Settings 中口令完全一致；
- UDP `39191` 组播未被路由器、VPN 或系统防火墙拦截；
- TCP `39192` 可从对方连接；
- Suxuan Desktop 正在运行。

排查顺序：

1. 在两台电脑 Settings 查看口令指纹，确认指纹一致；
2. 暂时断开会改变路由的 VPN，再测试；
3. 在系统防火墙中允许 Suxuan 接收 UDP `39191` 和 TCP `39192`；
4. 确认没有连接到访客 Wi-Fi 或客户端隔离网络；
5. 如果能看到节点但显示离线，重点检查 TCP `39192`；
6. 如果局域网完全禁止组播，使用同一局域网的普通网络也无法自动发现，当前版本没有云端发现或手动远端地址入口。

macOS/Linux 可测试 TCP：

```bash
nc -vz <对方IP> 39192
```

Windows PowerShell：

```powershell
Test-NetConnection <对方IP> -Port 39192
```

Desktop REST API 不用于解决局域网发现问题，也不开放到局域网。

## 4. MCP 显示 disconnected 或找不到工具

检查以下内容：

1. Suxuan Desktop 已启动；
2. MCP `command` 是安装包内的绝对路径；
3. macOS 文件有执行权限；
4. Windows 路径指向 `.exe`；
5. 客户端配置没有把 `suxuan-mcp` 当 HTTP URL；
6. 修改配置后已经重启 Codex 或 Claude；
7. 如果使用源码二进制，`-ipc` 是否指向当前 Hub 的 `var/hub.sock`，并且 API 请求是否携带开发 Token；
8. 运行 Hub 的系统用户和启动 MCP Client 的系统用户是否相同。

源码模式可以手动检查 socket：

```bash
test -S var/hub.sock
```

socket 不存在时启动 `make backend`。Windows不检查Unix socket，应确认按当前用户数据目录生成的Named Pipe端点；自定义数据目录应为MCP显式设置相同`-ipc`。`suxuan-mcp` 不接受 HTTP 请求，仅接受 MCP stdio 流量。

## 5. Codex 或 Claude 显示不可用

在启动 Suxuan 的同一用户终端执行：

```bash
codex --version
claude --version
```

如果命令不存在，安装对应 CLI 并完成登录。然后回到「智能体」点击「重新扫描」，查看 CLI 路径、版本与状态。

如果终端可用、Desktop 不可用：

- 安装包启动 Hub 时会读取当前用户的交互式登录 shell 环境，并自动补充当前用户常见的 CLI 目录；先完全退出并重新启动 Suxuan，再点击“重新检测”；
- macOS/Linux：如果 CLI 安装在自定义目录，确认该目录已加入启动 Desktop 可继承的 PATH；
- Windows：确认 CLI 已安装到当前用户可访问的位置，并重新启动 Suxuan；
- macOS/Linux：确认 shell profile 能在非交互输出环境下完成，且不会在环境输出前终止 shell；
- 自定义安装目录仍需写入登录 shell 的 PATH 或系统/用户 PATH；Suxuan 不递归扫描磁盘，也不扫描 IDE 扩展目录；
- 先用`team_agents`或待接收任务的执行智能体列表确认可用状态，再接受远程任务；接受后还需在 Desktop 选择本机项目目录和 Agent 执行。

## 6. 任务一直待接受

发起方的 `Sent` 页面显示任务一直没有被接受时：

1. 确认接收方 Suxuan Desktop 没有退出；
2. 确认接收方 Settings/Team 仍显示发起方在线；
3. 让接收方打开 Inbox 并刷新；
4. 确认任务目标 `person_id` 没有选错；
5. 检查接收方是否需要先完成输入文件同步；
6. 网络恢复后等待投递重试，禁止立即重复创建同一任务。

接收方必须在 Desktop 中接受任务；当前版本不支持通过 MCP 自动代替接收确认。

## 7. 任务接受后执行失败

在接收方任务详情中确认所选 Agent 可用于执行。常见原因：

- Agent CLI 登录过期；
- 工作目录不存在或没有权限；
- 输入文件未完整传输；
- Agent 进程被安全软件终止；
- 任务超时；
- 本机同时运行了过多 Agent 进程。

先用短任务验证 Agent，再重试业务任务。删除 SQLite 数据库不能绕过执行失败。

## 8. 任务结果没有回到发起方

接收方可能已经执行完成，但结果回传需要 Hub-to-Hub 连接仍可用。检查：

1. 两端是否仍使用相同口令；
2. TCP `39192` 是否被防火墙临时阻断；
3. 接收方 Sent/Inbox 的任务状态；
4. 发起方是否在 `team_task_wait` 中使用了正确的 `task_id`；
5. 让两端保持 Suxuan 运行一段时间，等待 outbox 重试。

如果任务最终进入失败状态，保留两端版本、时间点和脱敏日志，再按 [安全策略](../../SECURITY.md) 或项目问题流程报告。

## 9. 忘记口令或需要重置

可以在 Settings 清除局域网口令，再在两台电脑上设置新的相同口令。清除口令会停止当前局域网发现，但不会删除本地任务数据库。

删除数据库不用于重置网络口令。清空全部本地任务和配置时，先备份再移走用户数据目录。

## 10. 源码开发端口冲突

Hub 默认使用 `127.0.0.1:9090`，Vite 默认使用 `5173`。Vite 端口可以直接修改：

```bash
npm run dev -- --host localhost --port 4173
```

Hub 端口可以修改：

```bash
make backend SUXUAN_HTTP=127.0.0.1:9191
```

同时修改 `src/frontend/vite.config.ts` 中的代理目标，然后重启 Vite。
