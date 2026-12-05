# Suxuan（素弦）

**Pure-channel local multi-agent Studio and LAN task handoff for CLI coding agents.**

Suxuan connects the coding-agent CLIs already installed and authenticated on your computer—and across computers on your local network—without hosting accounts, API keys, or LLM model proxies. Collaborate with multiple agents in a local project room (`Studio`) or delegate tasks to a colleague's machine over an encrypted LAN channel (`Hub`), and extend Studio with local `suxuan.adapter.v1` CLI adapter plugins.

[Download Suxuan](https://github.com/RyzeAngler/RelayA/releases/latest) · [Try the demo](#try-the-desktop-demo) · [Run from source](#run-from-source) · [Connect your agent](#connect-your-agent-through-mcp) · [Adapter plugins](docs/public/adapter-plugins.md) · [Documentation](#documentation-and-contributing)

![Suxuan Studio conversation and collaboration canvas showing a file handoff from Codex to Antigravity and DeepSeek Harness.](docs/assets/public/studio-workbench.png)

*In this sample conversation, Codex delivers the order export specification, Antigravity reviews it, and DeepSeek Harness adds examples.*

## Why use Suxuan?

- **Pure engineering channel.** Zero account login, zero credential hosting, zero model proxying—every CLI keeps its native configuration home and login state.
- **Local multi-agent Studio.** Collaborate with built-in adapters (`codex`, `antigravity`, `deepseek-harness`, `claude`) and local `suxuan.adapter.v1` adapter plugins in any local directory (Git or non-Git), with live terminal / execution panes and read-only usage tracking.
- **Encrypted LAN task handoff.** Delegate a task with context files from Codex or Claude Code through MCP; the recipient reviews it in Suxuan, chooses a local project directory and CLI agent, and returns the summary and collected artifacts.

## How it works

1. **Connect the computers.** Run Suxuan on the same LAN and configure the same network key. Discovered colleagues appear in the Organization view.
2. **Send and review a task.** The sender's agent creates a task for a specific recipient through MCP. The recipient reviews the description, expected output, and attachments, then accepts or declines.
3. **Execute and return the result.** The recipient chooses a local directory and Codex or Claude Code. Suxuan runs the CLI agent, tracks progress, and delivers the summary and collected files back to the sender.

Each cross-computer task has one sender and one recipient. An organization can contain several discovered members, with separate tasks connecting them.

## Review and run incoming work

The task workbench brings sent and received tasks together. Filter by your involvement or task status, search by task, and expand a card to review its context and available actions.

![Suxuan task workbench with an expanded task, input files, project directory, and agent selection. Sample data.](docs/assets/public/suxuan-workbench.png)

After accepting a task, select a project directory with the native desktop picker and choose an available local agent. Input files must finish transferring before execution can start. Cancellation controls follow your role and the task's current state.

Codex and Claude Code use their locally installed CLI and credentials. The selected project directory stays on the receiving computer. Suxuan collects return files from a separate per-attempt result directory, validates the agent's file manifest, and makes the delivered artifacts available for download.

## Follow tasks and people

Open the relationship view from a task or member to see who sent and received related work. Explore the graph around a task or person, expand related tasks or collaborators, and jump back to a task's details.

![Suxuan relationship view showing a sample task between its sender and recipient.](docs/assets/public/suxuan-network.png)

*Task-centered relationship view with sample data.*

The Organization view shows discovered members and devices. Use the S icon to switch workspaces. Task details show the local project and agents eligible to run each incoming task. Settings include storage, profile, appearance, pairing and local service status.

## Local multi-agent Studio & CLI adapter plugins

Open a room in the sidebar and choose from the Studio-capable agents discovered on your computer—including the 4 built-in adapters (`codex`, `antigravity`, `deepseek-harness`, `claude`) and any verified local external plugin implementing `suxuan.adapter.v1`. The right pane follows each member's current turn (and supports splitting vertically for two agents). You can keep sending messages from chat while it is open. On supported Codex installations the pane attaches to the running native TUI.

Each submission creates a run. Open **运行依赖** above the chat to follow the turns and their dependencies. Select a turn to jump to its reply and delivered files. If a turn fails or is cancelled, its dependent turns are skipped and independent branches can finish.

In chat, open the collaboration canvas to follow file handoffs and read each member’s delivered documents. Studio stores session artifacts and shared memory under `docs/.suxuan/<session UUID>/` in the project.

**智能体** displays the name, version, executable path and status of locally detected CLIs. Each card includes a release check. **用量** shows Token usage, TTFT, TPS and tool, MCP, skill and rule calls for the selected agent. Electron hosts the UI independently and manages separate `suxuan-hub` and `suxuan-studio` backends, so a Hub failure does not close the local workspace.

See the [Studio user guide](docs/public/user-guide.md#10-本机工作台智能体与用量监控), [CLI adapter plugin specification](docs/public/adapter-plugins.md), and [Studio REST API](docs/public/desktop-rest-api.md#16-studio-api).

[Local agent catalog](docs/assets/public/studio-agents.png) · [Read-only usage monitoring](docs/assets/public/studio-monitor.png)

## Try the desktop demo

Use Node.js 22.12+ on the 22.x line, or Node.js 24.x, with npm. From the repository root, install the frontend and Electron dependencies, then open the demo.

```bash
npm --prefix src/frontend ci
npm --prefix desktop ci
npm --prefix src/frontend run demo
```

The demo builds the frontend and opens a visible Electron window with **20 tasks, 14 members, and 2 agents**. Its local mock API simulates acceptance, execution, cancellation, settings, and file downloads. Agent execution is simulated, and task data lives in memory. You can explore it without starting the Go Hub or installing agent CLIs.

Use the **演示** menu to reset the sample data, add an incoming task, or simulate a loading failure. See the [development quick-start guide](docs/public/quick-start.md) for more demo scenarios.

## Run from source

These instructions cover the `main` branch. Studio opens databases with the current schema. If an earlier development build created your `studio.db`, keep a backup and start with a fresh Studio database. See [database recovery](docs/public/troubleshooting.md).

### Prerequisites

- **Go 1.26 or later** for the Hub, Studio, and the MCP bridge.
- **Node.js 22.12+ (22.x) or 24.x**, npm, and Make for frontend development and desktop packaging.
- **Codex CLI, Antigravity CLI, DeepSeek Harness, Claude Code, or a `suxuan.adapter.v1` plugin**, installed and authenticated on your computer.
- **Two computers on the same LAN** for a cross-computer handoff.

```bash
make deps
make frontend-deps
make desktop-deps
make build
```

### Start the Hub, Studio, and desktop

Run each command block in a separate terminal from the repository root.

**1. Start the Go Hub.**

```bash
SUXUAN_API_TOKEN=suxuan-development-token make backend
```

**2. For browser development, start Studio.** Skip this command when using Electron. The desktop shell starts its own Studio process.

```bash
SUXUAN_STUDIO_API_TOKEN=suxuan-studio-development-token make studio
```

**3. Start the frontend development server.**

```bash
VITE_SUXUAN_API_TOKEN=suxuan-development-token \
VITE_SUXUAN_STUDIO_API_TOKEN=suxuan-studio-development-token \
npm --prefix src/frontend run dev
```

**4. For native directory pickers, open Electron.** Prepare its desktop resources once per checkout and rebuild them after backend changes. On Apple Silicon, run the first command below. For other platforms, use the matching target in the [release guide](docs/public/release.md).

```bash
npm --prefix desktop run package -- --platform mac --arch arm64 --format dir

SUXUAN_DEV_URL=http://localhost:5173 \
SUXUAN_DEV_API_TOKEN=suxuan-development-token \
npm --prefix desktop run dev
```

These shell examples use macOS/Linux syntax. The manually started Hub and Studio listen on ports 9090 and 9091 and store data under `var/`. Electron uses the running Hub through the development server. Its own Studio uses a dynamic loopback port and stores its database in the desktop user data directory.

For browser-only development, open [localhost:5173](http://localhost:5173). Use Electron for the complete directory-selection and execution flow. The [development quick-start guide](docs/public/quick-start.md) includes PowerShell equivalents and configurable paths.

### Connect two computers

1. Start Suxuan on both computers.
2. Open **Settings → Pairing** (`设置 → 跨机连接与密钥`). Generate a network key on one computer, copy it to the other, and save the connection on both. A key is 64 hexadecimal characters.
3. Check that the peer is connected and appears in **Organization** (`组织`).
4. Install and authenticate Codex CLI or Claude Code on the receiving computer, then open **智能体** to check the detected installation and select an eligible agent in the receiving task.
5. Register the sender's MCP bridge, send a task, and complete the review and execution steps on the receiving desktop.

Suxuan stores task state and files locally and exchanges them directly between Hubs over an authenticated, encrypted LAN connection. Delivery queues persist locally and retry interrupted transfers. The agent CLI connects to its configured model provider during execution.

### Connect your agent through MCP

In packaged Suxuan Desktop, choose **Suxuan → 安装 Suxuan 到 Codex…** in the native menu to install the Codex plugin. It bundles the Suxuan Skill and a native MCP bridge. The menu requires Codex CLI 0.154.0 or later and reports the CLI and configuration directory it used. Reload that Codex configuration after installation.

For a source checkout, build a plugin with the development Hub's IPC endpoint. This example targets Apple Silicon macOS. Use `x64` for Intel Macs. See the [plugin guide](plugins/suxuan-codex/README.md) for other platforms, upgrades, and isolated installation.

**Codex CLI**

```bash
node scripts/package-codex-plugin.mjs --platform mac --arch arm64 \
  --ipc "$PWD/var/hub.sock"
node scripts/install-codex-plugin.mjs \
  --marketplace "$PWD/release/codex-plugin/mac-arm64"
```

**Claude Code**

```bash
claude mcp add suxuan --scope user -- "$PWD/bin/suxuan-mcp" -ipc "$PWD/var/hub.sock"
```

Restart the client or reload its MCP configuration, then ask it to find a recipient with `team_members` and create a task with `team_delegate`.

```text
Find Lin in the Suxuan organization and send them a task to review the project's
release checklist. Ask for a summary of missing checks and a Markdown report.
Wait for the task result.
```

| MCP tools | Purpose |
| --- | --- |
| `team_profile`, `team_members`, `team_agents` | Read local identity, discover members, and inspect local agents |
| `team_delegate` | Create a task for a specific member |
| `team_tasks`, `team_task` | List tasks and read task details |
| `team_task_wait`, `team_task_cancel` | Wait for completion or cancel a task you sent |
| `team_result_fetch` | Retrieve a verified result artifact into the local Hub cache |
| `team_result_ack` | Acknowledge a terminal notification after reading the result and required files |

Automatic Codex result notifications require a separately verified original-host configuration. The current experimental adapter supports explicitly configured Unix hosts with Codex 0.154.0. Tasks report `return_delivery`, and query mode supports retrieving results by task ID. See the [plugin guide](plugins/suxuan-codex/README.md) for the configuration boundary and remaining Desktop verification.

The MCP bridge uses stdio and connects to the Hub through private local IPC. Packaged applications use their bundled `suxuan-mcp` and the desktop's default IPC endpoint. The [MCP guide](docs/public/mcp.md) includes configuration examples for Windows, packaged apps, and other MCP clients.

### Build desktop installers

The packaging pipeline targets macOS DMG for Apple Silicon and Intel, and Windows NSIS for x64. Run the matching target on a macOS or Windows build host.

```bash
make package-mac
# On a Windows build host with Make available
make package-windows
```

Installers bundle Electron, the frontend, `suxuan-hub`, `suxuan-studio`, `suxuan-mcp`, and the `suxuan-codex` plugin. Installed apps use the local agent CLIs for execution. Build output goes to `release/` (`Suxuan-<version>-<os>-<arch>.<ext>`). The current macOS packaging configuration skips code signing and notarization. See the [release guide](docs/public/release.md) for platform setup and installation details.

## Architecture

```mermaid
flowchart LR
    Agent["Sender's Codex / Claude Code"] -->|MCP stdio| MCP[suxuan-mcp]
    MCP -->|Private local IPC| Hub["Sender's suxuan-hub"]
    Hub <-->|Encrypted LAN| Peer["Recipient's suxuan-hub"]
    UI[Electron + React desktop] <-->|REST + SSE| Peer
    UI <-->|REST + SSE| Studio["Local suxuan-studio"]
    Studio -->|Built-in & suxuan.adapter.v1| CLIs["Local CLI Adapters"]
    Peer -->|Selected project directory| CLI[Local Codex / Claude Code]
    CLI -->|Summary + result files| Peer
```

Each computer runs independent `suxuan-studio` (local multi-agent collaboration + adapter plugins) and `suxuan-hub` (LAN cross-computer handoff) Go services that own their SQLite databases (`hub.db` / `studio.db`). Electron hosts the React interface independently and manages both packaged services.

The frontend uses React 19, TypeScript, and React Flow. The desktop shell uses Electron 39. Backend entry points live in `src/backend/cmd/`, the UI in `src/frontend/`, and desktop integration in `desktop/`. See the [architecture guide](docs/public/architecture.md) for process boundaries and data flow.

## Documentation and contributing

| Guide | Contents |
| --- | --- |
| [User guide](docs/public/user-guide.md) | Desktop setup, Studio collaboration, and two-computer task handoff |
| [CLI adapter plugins](docs/public/adapter-plugins.md) | `suxuan-adapter.json`, `suxuan.adapter.v1` protocol, and reference plugin |
| [Development quick start](docs/public/quick-start.md) | Source setup, demo, and local integration |
| [MCP guide](docs/public/mcp.md) | Client configuration, tools, and task inputs |
| [Troubleshooting](docs/public/troubleshooting.md) | Startup, discovery, execution, and transfer issues |
| [Development guide](docs/public/development.md) | Engineering workflow and verification commands |
| [Desktop REST API](docs/public/desktop-rest-api.md) | Local Hub & Studio REST APIs and event streams |
| [Release guide](docs/public/release.md) | Installer builds and release workflow |
| [Documentation guide](docs/README.md) | Directory structure, templates, and multi-agent documentation rules |

The linked guides currently use Chinese. See the [contribution guide](CONTRIBUTING.md) to get involved, and follow the [security policy](SECURITY.md) to report vulnerabilities.

## License

Suxuan is source-available under the [PolyForm Noncommercial License 1.0.0](LICENSE). Use, modification, and redistribution are subject to its noncommercial terms. Commercial use requires separate permission from the copyright holder.
