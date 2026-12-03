---
doc_type: public
title: "开发快速开始"
audience: developer
last_verified_at: 2026-12-02
source_of_truth:
  - "Makefile"
  - "src/frontend/vite.config.ts"
  - "desktop/service-manager.cjs"
  - "src/backend/cmd/suxuan-studio/"
---

# 开发快速开始

本页定义源码运行、修改和本地联调的最小流程。安装包流程见 [Suxuan 使用说明](user-guide.md)。

## 仅验证界面：假数据演示

依赖已经安装时，在仓库根目录直接执行：

```bash
npm --prefix src/frontend run demo
```

这会打开独立的 Electron 演示窗口，预置 20 个任务、14 位成员和 2 个智能体，无需 Go Hub。任务接受、执行状态、取消、设置、头像和文件下载可操作；执行约 9 秒后产生模拟结果。数据存在内存，选择项目目录不会运行真实 Agent 或修改项目文件。

首次运行先安装前端及桌面依赖：`npm --prefix src/frontend ci`、`npm --prefix desktop ci`。

可体验以下场景：

- **登录回归验证**：选择目录和智能体，再点击「接受并执行」；约 9 秒后可下载模拟报告。
- **错误回退演练**：观察模拟执行失败后的任务状态。
- **发布说明撰写**：从发起人视角请求取消，观察“取消中 → 已取消”。
- **搜索索引迁移**：输入文件传输期间，执行按钮保持不可用。

系统菜单 **演示** 可重置数据、模拟新任务或切换读取失败。普通刷新保留模拟状态，关闭演示后重新启动恢复初始数据。

## 1. 开发环境

| 工具 | 版本 | 用途 |
| --- | --- | --- |
| Go | 1.26 或更高 | 构建 Hub、Studio、MCP 和运行后端测试 |
| Node.js | 22 或更高 | 桌面打包；前端开发最低 20.19 |
| npm | 随 Node.js | 安装前端和 Electron 依赖 |
| Make | 较新版本 | 运行项目命令 |
| Git | 较新版本 | 获取代码和管理分支 |

检查版本：

```bash
go version
node --version
npm --version
make --version
git --version
```

Windows 开发可以使用 PowerShell；需要执行 Make 目标时可使用 Git Bash 或等价命令。

## 2. 获取源码

```bash
git clone <repository-url> Suxuan
cd Suxuan
```

所有相对路径都以仓库根目录为基准。

## 3. 安装依赖

```bash
make deps
make frontend-deps
make desktop-deps
```

Makefile 默认只对当前命令设置 `GOPROXY=https://goproxy.cn,direct`，不会修改全局 Go 配置。使用其他镜像时覆盖变量：

```bash
make deps GOPROXY=https://your-proxy.example.com,direct
```

前端和 Desktop 的 `package-lock.json` 与 `npm ci` 配套使用。`npm install` 产生的 lock 文件变更需单独审核。

## 4. 启动 Go Hub

```bash
SUXUAN_API_TOKEN=hub-development-token make backend
```

默认开发路径：

| 内容 | 路径 |
| --- | --- |
| SQLite | `var/hub.db` |
| Local IPC | `var/hub.sock`（macOS/Linux 开发） |
| 运行时数据 | `var/data/` |
| 任务文件 | `var/files/` |
| Desktop REST | `127.0.0.1:9090` |

Hub 会自动创建数据库、运行时目录和 socket。开发时可以通过 Make 变量覆盖路径：

```bash
make backend \
  SUXUAN_DB=./var/alice.db \
  SUXUAN_IPC=./var/alice.sock \
  SUXUAN_NAME=Alice \
  SUXUAN_EXTRA_ARGS='-display-name Alice'
```

常用参数见 `make backend` 对应的 `suxuan-hub -h`，包括 `-peer`、`-peer-host`、`-discovery-group` 和 `-discovery-port`。

本机工作台使用独立 Studio。在另一个终端运行：

```bash
SUXUAN_STUDIO_API_TOKEN=studio-development-token make studio
```

Studio 默认使用 `var/studio.db`、`var/studio.sock` 和 `127.0.0.1:9091`。对应覆盖变量是 `SUXUAN_STUDIO_DB`、`SUXUAN_STUDIO_IPC`、`SUXUAN_STUDIO_HTTP`。Hub使用`SUXUAN_API_TOKEN`，Studio使用独立的`SUXUAN_STUDIO_API_TOKEN`。直接启动服务可设置对应环境变量，或用`-api-token-stdin`从私有stdin读取一行Token；不接受将Token放入argv的`-api-token`参数。Go服务读入后立即清除管理Token环境变量，Agent和后台服务启动器也会剔除这些凭据。

项目可以是可访问的普通目录，也可以是 Git 仓库。所选 `codex`、`agy` 或 `dsh` 须已安装并完成原工具要求的认证。Studio 不安装 CLI 或代填 API Key。使用 Codex 时，Studio 会在 `$CODEX_HOME/config.toml`（默认 `~/.codex/config.toml`）注册所选项目为受信目录；`agy` 和 `dsh` 仅使用工作目录。在「智能体」页可查看服务启动时识别的安装路径和版本，安装或移除工具后可点击「重新扫描」。

以下环境变量可在启动 Studio 前设置：

| 变量 | 用途 |
| --- | --- |
| `SUXUAN_STUDIO_THREAD_SOURCE` | 显式指定 Codex 原生线程来源标记；不保证原生 GUI 侧边栏可见 |
| `SUXUAN_STUDIO_QUOTA_FILE` | 显式只读本机配额文件，格式见[第 10 节](#10-本机只读配额文件) |

开发启动时可用 `SUXUAN_STUDIO_CODEX_PATH`、`SUXUAN_STUDIO_ANTIGRAVITY_PATH` 或 `SUXUAN_STUDIO_DEEPSEEK_PATH` 提供某个本机安装的绝对路径作为扫描提示。候选文件须通过对应协议探测，无效提示会继续查找服务的 PATH。执行使用扫描得到的活动安装。聊天室成员留空模型时沿用 CLI 原生默认值，显式选择只对该成员生效。

## 5. 启动 React Desktop

另开终端：

```bash
cd src/frontend
VITE_SUXUAN_API_TOKEN=hub-development-token \
VITE_SUXUAN_STUDIO_API_TOKEN=studio-development-token \
npm run dev
```

打开 <http://localhost:5173/>。Vite 将 `/api/studio/*` 代理到 Studio `127.0.0.1:9091`，其余 `/api/*` 代理到 Hub `127.0.0.1:9090`。两项前端 Token 必须分别匹配对应后端。省略 Make Token 变量时，默认是 `suxuan-development-token`。

如果修改后端 HTTP 端口或前端 Origin，也要同步修改 Makefile 参数和 `src/frontend/vite.config.ts` 的 proxy target。

浏览器开发页没有原生路径选择器，也不提供手动输入替代。添加项目或验证双服务托管时，请使用 Electron 开发壳。首次先为本机平台准备桌面资源，例如 macOS Apple Silicon：

```bash
npm --prefix desktop run package -- --platform mac --arch arm64 --format dir
```

其他平台和架构参数见[发布与安装包](release.md)。然后再开终端启动开发壳：

macOS/Linux：

```bash
SUXUAN_DEV_URL=http://localhost:5173 \
SUXUAN_DEV_API_TOKEN=hub-development-token \
npm --prefix desktop run dev
```

Windows PowerShell：

```powershell
$env:SUXUAN_DEV_URL = "http://localhost:5173"
$env:SUXUAN_DEV_API_TOKEN = "hub-development-token"
npm --prefix desktop run dev
```

该配置让 Electron 连接第 4 节已启动的 Hub，`SUXUAN_DEV_API_TOKEN` 必须匹配它的 Token。Electron 同时会从桌面资源启动自己管理的 Studio，分配动态端口和独立随机 Token；该 Studio 与手动运行的 `9091` 服务分别运行。preload 提供的动态连接信息优先于 Vite 的 Studio Token。停止手动 Studio 后再用 Electron，可避免同时占用相同 `studio.db` 或 IPC 端点。

开发壳通过受限 IPC 打开原生目录选择器。正式包的页面由独立静态服务提供，Hub 或 Studio 启动失败时可在页面重试对应服务。

## 6. 验证 Hub

```bash
curl --fail http://127.0.0.1:9090/api/v1/health
curl --fail -H 'Authorization: Bearer hub-development-token' http://127.0.0.1:9090/api/v1/local-node
curl --fail -H 'Authorization: Bearer hub-development-token' http://127.0.0.1:9090/api/v1/connection
curl --fail -H 'Authorization: Bearer studio-development-token' http://127.0.0.1:9091/api/studio/v1/health
```

健康检查返回 HTTP 200 且 JSON 中 `code` 为 `0`，表示 REST 服务已启动。打开 Settings 配置局域网口令，再通过两台开发实例验证发现和任务投递。

Studio 的 health 和 SSE 都需要 Bearer。验证本机协作可在工作台创建项目和聊天室，选择多个 Agent 后发言；模型认证失败应查看对应回答状态和错误，版本检测通过不代表认证可用。

## 7. 本地 MCP 联调

先构建二进制：

```bash
make build
```

开发 MCP 配置示例：

```json
{
  "mcpServers": {
    "suxuan": {
      "command": "/absolute/path/Suxuan/bin/suxuan-mcp",
      "args": ["-ipc", "/absolute/path/Suxuan/var/hub.sock"]
    },
    "suxuan-studio": {
      "command": "/absolute/path/Suxuan/bin/suxuan-studio-mcp",
      "args": ["-ipc", "/absolute/path/Suxuan/var/studio.sock"]
    }
  }
}
```

`suxuan-mcp` 由 MCP Client 通过 stdio 启动，日志仅写入 stderr。`suxuan-mcp` 不提供 HTTP 接口，stdout 仅用于 MCP 协议数据。

`suxuan-studio-mcp` 同样使用 stdio，只提供三个只读 Studio 工具，要求显式绝对 IPC 路径。可用 `make studio-mcp` 直接启动开发桥；它需要已运行的 Studio 和一个 MCP Client，普通终端启动后不会打印交互菜单。完整配置见[MCP 使用指南](mcp.md#7-studio-只读-mcp)。`make build` 同时产出 Hub、Studio 及两个 MCP 二进制。

## 8. 测试和构建

```bash
make test
make build

cd src/frontend
npm run test
npm run build
```

后端测试覆盖领域模型、Local RPC、REST、SQLite、Hub 协议、跨节点投递和并发边界；前端 Vitest 覆盖 API 请求契约和结果展示边界，TypeScript/Vite 构建作为生产静态检查。

## 9. 停止和清理开发数据

在运行 Hub、Studio 或 Vite 的终端按 `Ctrl-C`；退出 Electron 会停止由它管理的服务和进程树。开发数据在 `var/`，该目录已经被 Git 忽略。

开发数据重新初始化流程：

1. 先停止 Hub、Studio 和开发 MCP Client；
2. 确认目录中没有需要保留的数据库或任务文件；
3. 将 `var/` 改名为 `var.backup-<date>` 或移到仓库外；
4. 重新运行 `make backend` 与 `make studio`。

安装包数据目录不适用上述开发数据清理流程。数据备份和迁移见 [Suxuan 使用说明](user-guide.md) 与 [故障排查](troubleshooting.md)。

## 10. 本机只读配额文件

当前配额观察器读取显式本机文件，没有厂商订阅配额 API 接入。文件必须是绝对路径，内容为单个 JSON 对象：

```json
{
  "pools": [
    {
      "provider": "codex",
      "pool_name": "five-hour",
      "remaining_percent": 65,
      "reset_at": "2026-11-27T20:00:00Z",
      "observed_at": "2026-11-27T15:00:00Z"
    }
  ]
}
```

这是文件格式示例，数值不是实际账户配额。要显示在三个 Agent 的摘要中，`provider` 使用 `codex`、`antigravity` 或 `deepseek-harness`；`pool_name` 非空，`remaining_percent` 必须为 `0..100`，未知 `reset_at` 为 `null`。可省略 `observed_at`，此时使用读取时间。在启动 Studio 的环境中设置：

```bash
SUXUAN_STUDIO_QUOTA_FILE=/absolute/path/quota.json \
SUXUAN_STUDIO_API_TOKEN=studio-development-token make studio
```

观察器每 30 秒及手动刷新时读取文件，不修改它，也不读取浏览器登录态、Token 或工具认证数据库。未配置文件时显示来源不可用；读取失败或新文件缺少旧池时，旧快照保留并标记 `stale`。空 `pools` 不会把旧配额伪装成新鲜数据。
