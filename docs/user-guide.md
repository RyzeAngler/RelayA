# RelayA 使用说明

我们按本说明完成 RelayA 安装包的安装、配置、MCP 接入和双机任务流程。

## 1. 环境要求

两台电脑分别准备：

- RelayA 桌面安装包；
- 已安装并完成登录的 Codex 或 Claude CLI；
- 同一局域网连接；
- 一个仅用于两台电脑的 256-bit 网络密钥（64 位十六进制字符串）。

当前安装包支持 macOS 和 Windows。Linux 仅支持源码运行和开发联调。

## 2. 安装 RelayA

### macOS

1. 打开 `.dmg` 文件。
2. 将 RelayA 拖入 `Applications`。
3. 从“应用程序”启动 RelayA。
4. macOS 出现未验证开发者提示时，在“系统设置 → 隐私与安全性”允许打开 RelayA，再次启动。

### Windows

1. 打开 `.exe` 安装程序。
2. 按安装向导选择安装目录。
3. 使用开始菜单或桌面快捷方式启动 RelayA。

安装包包含 Desktop 和本机 `relay-hub`。Desktop 启动时自动启动 Hub，退出 Desktop 时停止由其启动的 Hub。接收任务期间保持 RelayA 运行。

## 3. 配置身份和连接口令

电脑 A、电脑 B 分别执行以下步骤：

1. 打开 `Settings`。
2. 设置本机显示名称，例如“开发机 Alice”和“测试机 Bob”。
3. 打开“局域网连接”。
4. 在“局域网连接”中点击“生成”，或输入另一台设备生成的 64 位十六进制网络密钥。
5. 点击“保存”。
6. 查看发现地址、节点端口和已发现 RelayA 列表。

两台电脑的网络密钥必须完全一致，大小写参与匹配，不能包含空格。密钥不写入广播 beacon；页面只显示密钥指纹。请通过安全方式复制密钥，不要写入聊天记录或提交 Git。

默认网络参数：

| 类型 | 默认值 | 作用 |
| --- | --- | --- |
| UDP 组播 | `239.255.90.65:39191` | 发现同一口令的 RelayA |
| TCP | `39192` | 建立加密 Hub-to-Hub 连接 |
| Desktop REST | `127.0.0.1` 动态端口 | 本机 Desktop API |

节点发现失败时，检查两台电脑的局域网连通性，以及系统防火墙是否允许 UDP `39191` 和 TCP `39192`。Desktop REST 不开放到局域网。

## 4. 检测本机 Agent

在每台电脑上执行：

```bash
codex --version
claude --version
```

打开 RelayA 的 `Agents` 页面，点击“重新检测”。Codex 或 Claude 显示为在线后，才可作为任务执行 Agent。

RelayA 使用启动进程的系统用户检测 Agent。安装包启动 Hub 前会先读取当前用户的交互式登录 shell 环境，再在此基础上补充当前用户常见的 CLI 安装目录（macOS/Linux 的 `~/.local/bin`、npm/pnpm、Volta、Cargo、nvm 目录，以及 macOS Homebrew；Windows 的用户级 npm/pnpm、Volta、Cargo 目录）。检测到的 CLI 会保存为绝对路径，后续任务也使用同一个路径，并以选择的项目目录启动。终端可执行而 Desktop 仍检测失败时，按 [故障排查](troubleshooting.md) 处理自定义 PATH、登录状态和权限。

## 5. 配置 MCP

任务发起电脑需要将安装包内的 `relay-mcp` 注册到 Codex 或 Claude。`relay-mcp` 使用 MCP `stdio`，由 MCP Client 按需启动，不作为常驻服务运行。

配置方式和工具列表见 [MCP 使用指南](mcp.md)。配置完成后重启 Codex 或 Claude，并确认 `team_profile`、`team_members`、`team_delegate` 等工具可用。

## 6. 双机任务流程

### 电脑 A：发起任务

1. 调用 `team_profile`，确认本机身份和 Hub 状态。
2. 调用 `team_members`，查询电脑 B 的 `person_id`。
3. 调用 `team_delegate`，填写目标 `person_id`、标题、任务描述和期望输出。
4. 保存返回的 `task_id`。

电脑 A 的 `Sent` 页面显示任务。

### 电脑 B：接受并执行

1. 打开 `Inbox`。
2. 打开收到的任务，查看任务描述、输入文件和期望结果。
3. 点击“接受任务”，先认领任务。
4. 点击“选择项目目录”，在本机原生目录选择器中选择要作为工作目录的项目。
5. 选择在线且空闲的 Codex 或 Claude，点击“执行任务”。

RelayA 将项目目录保存到接收方本地 Attempt，在同一事务中把任务推进到“启动中”，再放入本机执行队列并启动选择的 Agent。禁止同时手动启动同一任务的第二个执行进程。

### 电脑 A：获取结果

调用 `team_task_wait`，传入 `task_id`。任务进入完成、失败、拒绝或取消状态后，返回任务详情和结果。

## 7. 任务状态

| 状态 | 含义 |
| --- | --- |
| 待发送/投递中 | 任务已保存，等待对方确认收到 |
| 待接受 | 对方已收到任务，等待 Inbox 决策 |
| 已接受 | 对方已接受任务，准备执行 |
| 执行中 | Codex 或 Claude 正在运行 |
| 已完成 | Agent 已返回结果 |
| 已拒绝 | 接收方拒绝执行 |
| 已失败 | 传输、文件、Agent 或执行失败 |
| 已取消 | 发起方取消任务 |

## 8. 数据目录

安装包使用系统用户数据目录，不写入应用安装目录：

- macOS：`~/Library/Application Support/RelayA/data/`
- Windows：`%APPDATA%\RelayA\data\`

目录内容包括 SQLite 数据库、运行时 socket、任务文件和传输临时文件。卸载应用不自动删除用户数据。升级前保留 `data/` 目录，迁移前先备份。

## 9. 安全约束

- 不在不可信公共网络中使用网络密钥。
- 网络密钥不提交 Git，不写入聊天记录或问题报告。
- Desktop REST 保持绑定 `127.0.0.1`。
- 首次联调使用低风险任务。
- 任务描述和输入文件发送前确认目标电脑可信。

异常处理见 [故障排查](troubleshooting.md)。
