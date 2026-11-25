# RelayA

**Hand off agent tasks to another computer on your local network.**

RelayA connects the Codex and Claude Code agents you and your colleagues use on your computers. Ask your agent to send a task to a colleague through MCP. They review the request in RelayA, choose a local project directory and agent, and send the result back through the same task.

[Try the demo](#try-the-desktop-demo) · [Run from source](#run-from-source) · [Connect your agent](#connect-your-agent-through-mcp) · [Documentation](#documentation-and-contributing)

![RelayA task workbench with an expanded task, input files, project directory, and agent selection. Sample data.](docs/assets/relaya-workbench.png)

*The desktop workbench with sample data. The current interface uses Chinese labels.*

## Why use RelayA?

- **Delegate from your existing agent.** Codex or Claude Code can find a colleague, send a task with context files, and wait for the result through MCP.
- **Choose how work runs on your computer.** Review and accept an incoming task, then select the local project directory and CLI agent before starting execution.
- **Keep the handoff in one place.** Follow task status, inspect the returned summary, and download result files from the task card.

## How it works

1. **Connect the computers.** Run RelayA on the same LAN and configure the same network key. Discovered colleagues appear in the Organization view.
2. **Send and review a task.** The sender's agent creates a task for a specific recipient through MCP. The recipient reviews the description, expected output, and attachments, then accepts or declines.
3. **Execute and return the result.** The recipient chooses a local directory and Codex or Claude Code. RelayA runs the CLI agent, tracks progress, and delivers the summary and collected files back to the sender.

Each task has one sender and one recipient. An organization can contain several discovered members, with separate tasks connecting them.

## Review and run incoming work

The task workbench brings sent and received tasks together. Filter by your involvement or task status, search by task, and expand a card to review its context and available actions.

After accepting a task, select a project directory with the native desktop picker and choose an available local agent. Input files must finish transferring before execution can start. Cancellation controls follow your role and the task's current state.

Codex and Claude Code use their locally installed CLI and credentials. The selected project directory stays on the receiving computer. RelayA collects return files from a separate per-attempt result directory, validates the agent's file manifest, and makes the delivered artifacts available for download.

## Follow tasks and people

Open the relationship view from a task or member to see who sent and received related work. Explore the graph around a task or person, expand related tasks or collaborators, and jump back to a task's details.

![RelayA relationship view showing a sample task between its sender and recipient.](docs/assets/relaya-network.png)

*Task-centered relationship view with sample data.*

The Organization view shows discovered members and devices. The Agents view detects local Codex and Claude Code installations. Settings cover your profile, task preferences, and LAN connection.

## Try the desktop demo

Use Node.js 22.12 or later and npm. From the repository root, install the frontend and Electron dependencies, then open the demo.

```bash
npm --prefix src/frontend ci
npm --prefix desktop ci
npm --prefix src/frontend run demo
```

The demo builds the frontend and opens a visible Electron window with **20 tasks, 14 members, and 2 agents**. Its local mock API simulates acceptance, execution, cancellation, settings, and file downloads. Agent execution is simulated, and task data lives in memory. You can explore it without starting the Go Hub or installing agent CLIs.

Use the **演示** menu to reset the sample data, add an incoming task, or simulate a loading failure. See the [development quick-start guide](docs/quick-start.md) for more demo scenarios.

## Run from source

RelayA is in early development, with the application version currently set to `0.1.0`.

### Prerequisites

- **Go 1.26 or later** for the Hub and MCP binaries.
- **Node.js 22.12 or later**, npm, and Make for frontend development and desktop packaging.
- **Codex CLI or Claude Code**, installed and authenticated on the computer that will execute real tasks.
- **Two computers on the same LAN** for a cross-computer handoff.

```bash
git clone https://github.com/RyzeAngler/RelayA.git
cd RelayA
make deps
make frontend-deps
make desktop-deps
make build
```

### Start the Hub and desktop

Run each command block in a separate terminal from the repository root.

**1. Start the Go Hub.**

```bash
make backend
```

**2. Start the frontend development server.**

```bash
VITE_RELAYA_API_TOKEN=relaya-development-token npm --prefix src/frontend run dev
```

**3. Open the Electron desktop.**

```bash
RELAYA_DEV_URL=http://localhost:5173 \
RELAYA_DEV_API_TOKEN=relaya-development-token \
npm --prefix desktop run dev
```

These shell examples use macOS/Linux syntax. The development Hub listens on `127.0.0.1:9090` and stores data under `var/`. Both frontend and Electron tokens must match the Hub's `RELAYA_API_TOKEN` setting. Electron connects to this running Hub and provides the native project-directory picker.

For browser-only development, open [localhost:5173](http://localhost:5173). Use Electron for the complete directory-selection and execution flow. The [development quick-start guide](docs/quick-start.md) includes PowerShell equivalents and configurable paths.

### Connect two computers

1. Start RelayA on both computers.
2. Open **Settings → LAN connection** (`设置 → 局域网连接`). Generate a network key on one computer, copy it to the other, and save the connection on both. A key is 64 hexadecimal characters.
3. Check that the peer is connected and appears in **Organization** (`组织`).
4. Install and authenticate Codex CLI or Claude Code on the receiving computer, then refresh detection in **Agents** (`智能体`).
5. Register the sender's MCP bridge, send a task, and complete the review and execution steps on the receiving desktop.

RelayA stores task state and files locally and exchanges them directly between Hubs over an authenticated, encrypted LAN connection. Delivery queues persist locally and retry interrupted transfers. The agent CLI connects to its configured model provider during execution.

### Connect your agent through MCP

In packaged RelayA Desktop, choose **RelayA → 安装 RelayA 到 Codex…** in the native menu to install the Codex plugin. It bundles the RelayA Skill and a native MCP bridge. The menu requires Codex CLI 0.154.0 or later and reports the CLI and configuration directory it used. Reload that Codex configuration after installation.

For a source checkout, build a plugin with the development Hub's IPC endpoint. This example targets Apple Silicon macOS. Use `x64` for Intel Macs. See the [plugin guide](plugins/relaya-codex/README.md) for other platforms, upgrades, and isolated installation.

**Codex CLI**

```bash
node scripts/package-codex-plugin.mjs --platform mac --arch arm64 \
  --ipc "$PWD/var/relaya.sock"
node scripts/install-codex-plugin.mjs \
  --marketplace "$PWD/release/codex-plugin/mac-arm64"
```

**Claude Code**

```bash
claude mcp add relaya --scope user -- "$PWD/bin/relay-mcp" -ipc "$PWD/var/relaya.sock"
```

Restart the client or reload its MCP configuration, then ask it to find a recipient with `team_members` and create a task with `team_delegate`.

```text
Find Lin in the RelayA organization and send them a task to review the project's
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

Automatic Codex result notifications require a separately verified original-host configuration. The current experimental adapter supports explicitly configured Unix hosts with Codex 0.154.0. Tasks report `return_delivery`, and query mode supports retrieving results by task ID. See the [plugin guide](plugins/relaya-codex/README.md) for the configuration boundary and remaining Desktop verification.

The MCP bridge uses stdio and connects to the Hub through private local IPC. Packaged applications use their bundled `relay-mcp` and the desktop's default IPC endpoint. The [MCP guide](docs/mcp.md) includes configuration examples for Windows, packaged apps, and other MCP clients.

### Build desktop installers

The packaging pipeline targets macOS DMG for Apple Silicon and Intel, and Windows NSIS for x64. Run the matching target on a macOS or Windows build host.

```bash
make package-mac
# On a Windows build host with Make available
make package-windows
```

Installers bundle Electron, the frontend, `relay-hub`, and `relay-mcp`. Installed apps use the local agent CLI for execution. Build output goes to `release/`. The current macOS packaging configuration skips code signing and notarization. See the [release guide](docs/release.md) for platform setup and installation details.

## Architecture

```mermaid
flowchart LR
    Agent["Sender's Codex / Claude Code"] -->|MCP stdio| MCP[relay-mcp]
    MCP -->|Private local IPC| Hub["Sender's Go Hub"]
    Hub <-->|Encrypted LAN| Peer["Recipient's Go Hub"]
    UI[Electron + React desktop] <-->|REST + SSE| Peer
    Peer -->|Selected project directory| CLI[Local Codex / Claude Code]
    CLI -->|Summary + result files| Peer
```

Each computer runs a Go Hub that owns SQLite persistence, task delivery, file transfers, and agent execution. Electron hosts the React interface and manages the packaged Hub process. The MCP bridge forwards agent tool calls to the local Hub.

The frontend uses React 19, TypeScript, and React Flow. The desktop shell uses Electron 39. Backend entry points live in `src/backend/cmd/`, the UI in `src/frontend/`, and desktop integration in `desktop/`. See the [architecture guide](docs/architecture.md) for process boundaries and data flow.

## Documentation and contributing

| Guide | Contents |
| --- | --- |
| [User guide](docs/user-guide.md) | Desktop setup and a two-computer task handoff |
| [Development quick start](docs/quick-start.md) | Source setup, demo, and local integration |
| [MCP guide](docs/mcp.md) | Client configuration, tools, and task inputs |
| [Troubleshooting](docs/troubleshooting.md) | Startup, discovery, execution, and transfer issues |
| [Development guide](docs/development.md) | Engineering workflow and verification commands |
| [Desktop REST API](docs/desktop-rest-api.md) | Local API and event stream |
| [Release guide](docs/release.md) | Installer builds and release workflow |

The linked guides currently use Chinese. See the [contribution guide](CONTRIBUTING.md) to get involved, use [GitHub Issues](https://github.com/RyzeAngler/RelayA/issues) for bug reports, and follow the [security policy](SECURITY.md) to report vulnerabilities.

## License

RelayA is source-available under the [PolyForm Noncommercial License 1.0.0](LICENSE). Use, modification, and redistribution are subject to its noncommercial terms. Commercial use requires separate permission from the copyright holder.
