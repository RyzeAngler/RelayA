# 开发快速开始

本页定义源码运行、修改和本地联调的最小流程。安装包流程见 [RelayA 使用说明](user-guide.md)。

## 仅验证界面：假数据演示

依赖已经安装时，在仓库根目录直接执行：

```bash
npm --prefix src/frontend run demo
```

这会打开独立的 Electron 演示窗口，预置 20 个任务、14 位成员和 2 个智能体，无需 Go Hub。任务接受、执行状态、取消、设置、头像和文件下载可操作；执行约 9 秒后产生模拟结果。数据存在内存，选择项目目录不会运行真实 Agent 或修改项目文件。

首次运行先安装前端及桌面依赖：`npm --prefix src/frontend ci`、`npm --prefix desktop ci`。

可体验以下场景：

- **登录回归验证**：接受任务，选择目录和 Agent，再执行；约 9 秒后可下载模拟报告。
- **错误回退演练**：观察模拟执行失败后的任务状态。
- **发布说明撰写**：从发起人视角请求取消，观察“取消中 → 已取消”。
- **搜索索引迁移**：输入文件传输期间，执行按钮保持不可用。

系统菜单 **演示** 可重置数据、模拟新任务或切换读取失败。普通刷新保留模拟状态，关闭演示后重新启动恢复初始数据。

## 1. 开发环境

| 工具 | 版本 | 用途 |
| --- | --- | --- |
| Go | 1.26 或更高 | 构建 Hub、MCP 和运行后端测试 |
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
git clone <repository-url> RelayA
cd RelayA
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
make backend
```

默认开发路径：

| 内容 | 路径 |
| --- | --- |
| SQLite | `var/relaya.db` |
| Local IPC | `var/relaya.sock`（macOS/Linux 开发） |
| 运行时数据 | `var/data/` |
| 任务文件 | `var/files/` |
| Desktop REST | `127.0.0.1:9090` |

Hub 会自动创建数据库、运行时目录和 socket。开发时可以通过 Make 变量覆盖路径：

```bash
make backend \
  RELAYA_DB=./var/alice.db \
  RELAYA_IPC=./var/alice.sock \
  RELAYA_NAME=Alice \
  RELAYA_EXTRA_ARGS='-display-name Alice'
```

常用参数见 `make backend` 对应的 `relay-hub -h`，包括 `-peer`、`-peer-host`、`-discovery-group` 和 `-discovery-port`。

## 5. 启动 React Desktop

另开终端：

```bash
cd src/frontend
npm run dev
```

打开 <http://localhost:5173/>。Vite 会将 `/api/*` 代理到 `127.0.0.1:9090`。开发 Hub 默认使用 `relaya-development-token`，启动 Vite 时需要传入同一个 Token：

```bash
VITE_RELAYA_API_TOKEN=relaya-development-token npm run dev
```

如果修改后端 HTTP 端口或前端 Origin，也要同步修改 Makefile 参数和 `src/frontend/vite.config.ts` 的 proxy target。

上述方式是在浏览器中运行 React 页面，只适合验证 REST/SSE；浏览器没有本机原生项目目录选择器，不能完成“选择项目后执行”的完整链路。要验证和正式 Desktop 一致的目录选择流程，再开一个终端启动 Electron 开发壳：

macOS/Linux：

```bash
RELAYA_DEV_URL=http://localhost:5173 \
RELAYA_DEV_API_TOKEN=relaya-development-token \
npm --prefix desktop run dev
```

Windows PowerShell：

```powershell
$env:RELAYA_DEV_URL = "http://localhost:5173"
$env:RELAYA_DEV_API_TOKEN = "relaya-development-token"
npm --prefix desktop run dev
```

Electron 开发壳不会再启动第二个 Hub，而是连接第 4 节已经启动的 `127.0.0.1:9090` Hub；`RELAYA_DEV_API_TOKEN` 必须与 `RELAYA_API_TOKEN` 相同。开发壳通过受限 IPC 打开原生“选择项目目录”对话框，项目路径只提交给本机 REST 接口。

## 6. 验证 Hub

```bash
curl --fail http://127.0.0.1:9090/api/v1/health
curl --fail -H 'Authorization: Bearer relaya-development-token' http://127.0.0.1:9090/api/v1/local-node
curl --fail -H 'Authorization: Bearer relaya-development-token' http://127.0.0.1:9090/api/v1/connection
```

健康检查返回 HTTP 200 且 JSON 中 `code` 为 `0`，表示 REST 服务已启动。打开 Settings 配置局域网口令，再通过两台开发实例验证发现和任务投递。

## 7. 本地 MCP 联调

先构建二进制：

```bash
make build
```

开发 MCP 配置示例：

```json
{
  "mcpServers": {
    "relaya": {
      "command": "/absolute/path/RelayA/bin/relay-mcp",
      "args": ["-ipc", "/absolute/path/RelayA/var/relaya.sock"]
    }
  }
}
```

`relay-mcp` 由 MCP Client 通过 stdio 启动，日志仅写入 stderr。`relay-mcp` 不提供 HTTP 接口，stdout 仅用于 MCP 协议数据。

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

在运行 Hub 或 Vite 的终端按 `Ctrl-C`。开发数据在 `var/`，该目录已经被 Git 忽略。

开发数据重新初始化流程：

1. 先停止 Hub；
2. 确认目录中没有需要保留的数据库或任务文件；
3. 将 `var/` 改名为 `var.backup-<date>` 或移到仓库外；
4. 重新运行 `make backend`。

安装包数据目录不适用上述开发数据清理流程。数据备份和迁移见 [RelayA 使用说明](user-guide.md) 与 [故障排查](troubleshooting.md)。
