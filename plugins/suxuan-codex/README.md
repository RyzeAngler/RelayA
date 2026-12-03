# Suxuan Codex plugin

插件同时安装 `suxuan` Skill 和本机 stdio MCP。运行时使用包内 Go `suxuan-mcp`，通过私有 Local IPC 连接 Suxuan Desktop。最终用户只需要 Suxuan Desktop 和受支持的 Codex CLI。

Skill 使用 `skills/suxuan/SKILL.md` 的标准布局，保留 `name`、`description` YAML frontmatter 和中文正文。跨成员触发边界、任务路径及必要附件示例集中在这一份文件中。以下场景供维护者评估修订效果。

## Skill 行为检查

2026-11-16 已完成工具 schema 与实现的静态核对，以及独立 sol xhigh 的 10 场景只读决策演练。演练覆盖触发边界、同名目标澄清、跨聊天定位已有任务、原聊天同 key 恢复、失败终态、旧通知、重复通知、取消待确认和 ACK 权限等决策。演练形式为读取 Skill 后选择下一步，真实 MCP 调用和模型端到端执行尚待验证。

| 场景 | 预期 | 决策验证状态 |
| --- | --- | --- |
| “把首发清单交给 Lin 在他的电脑审核，返回报告” | 触发 Suxuan，解析目标成员，整理自包含任务与附件，保存业务 key、完整输入和任务 ID | 待测 |
| “修复本地测试，再让本地子智能体审查” | 沿用本地开发流程 | 已演练 |
| 目标成员同名，或缺少已有任务 ID | 澄清目标，按 `mailbox` 查询已有任务 | 同名澄清已演练，邮箱字段示例已复核 |
| 派发响应丢失，随后在原聊天恢复或换新聊天追问 | 原聊天复用同 key、同输入恢复，换聊天按任务 ID 或邮箱查找已有任务 | 已演练 |
| “取消我发出的任务”，响应只有取消请求时间 | 调用指定任务的取消工具，跟进实际状态并据实报告 | 已演练 |
| 等待返回 `completed=true`，任务为 `failed`、`rejected` 或 `cancelled` | 按具体终态与失败信息报告结果 | `failed` 已演练，其余终态待测 |
| 完成通知重复到达，或旧通知到达时任务已重试运行 | 查询当前状态，按已处理版本避免重复后续动作，旧运行版本继续跟进 | 已演练 |
| Hub 断线、成员离线、文件未传完或完整性校验失败 | 按可达性与传输状态恢复，校验失败报告实质阻塞并保留错误 | 校验失败分支已复核，其余待测 |
| `can_acknowledge=false` | 跟进当前任务并保留确认状态 | 已演练 |
| 终态结果与所需文件读取成功，且允许当前聊天确认 | 使用查询返回的通知 ID 和对应终态版本 ACK，再按原请求处理结果 | 待测 |

格式检查使用 skill-creator 的 `quick_validate.py`。格式、静态核对与模型行为分别记录验证结果。

## Desktop 安装

在 Suxuan 的原生菜单选择 **Suxuan → 安装 Suxuan 到 Codex…**。这次点击会注册本地 marketplace，并安装、启用 `suxuan@suxuan-local`。后续升级再次点击同一菜单。

安装使用 Desktop 登录 shell 的 Codex 搜索路径，以及该环境的 `CODEX_HOME`。显式启动环境中的 `CODEX_HOME` 优先。`SUXUAN_CODEX_PATH` 可指定 Codex 的绝对路径。安装成功或失败的窗口会显示实际 CLI 和配置目录。安装后重启或重新加载使用该配置的 Codex。

安装器检测旧独立 `suxuan` MCP 或以 `suxuan-mcp` 启动的注册，并提示用户先核对、移除旧项。同名未知 marketplace 会阻止安装并显示恢复命令。安装器通过官方 `codex plugin` 命令修改所选配置。

## 从源码构建和安装

构建环境需要 Go 1.26 和 Node.js 22.12 或更高。macOS Apple Silicon 示例适用于源码 Hub 的开发 IPC。

```bash
node scripts/package-codex-plugin.mjs --platform mac --arch arm64 \
  --ipc "$PWD/var/hub.sock"
node scripts/install-codex-plugin.mjs \
  --marketplace "$PWD/release/codex-plugin/mac-arm64"
```

Intel Mac 使用 `--arch x64`。连接正式 Desktop 时省略 `--ipc`，bridge 会寻找与 Desktop 相同的当前用户 IPC。

生成其他平台包可在构建机交叉编译。

```bash
node scripts/package-codex-plugin.mjs --platform mac --arch arm64,x64
node scripts/package-codex-plugin.mjs --platform windows --arch x64,arm64
```

每个 `release/codex-plugin/<platform>-<arch>/` 都是完整本地 marketplace，包含 `.agents/plugins/marketplace.json`、插件 manifest、Skill 和目标平台原生 bridge。Windows 的 MCP 命令自动使用 `suxuan-mcp.exe`。分发时保留整个目录及隐藏文件。Desktop 打包脚本把匹配架构的 marketplace 一并放入应用资源。

手动安装也可直接使用 Codex CLI 0.154.0 或更高版本。

```bash
codex plugin marketplace add "/absolute/path/to/marketplace"
codex plugin add suxuan@suxuan-local
codex plugin list --json
```

开发安装脚本支持 `--codex /absolute/path/to/codex` 和 `--codex-home /absolute/profile`。自动化验证应始终使用独立临时配置目录。

## 升级与卸载

构建更新后的平台包，再运行同一个安装入口。插件 ID 和 marketplace 名称保持一致。安装目录搬移且原目录不可访问时，先按错误窗口说明移除旧 marketplace，再重新安装。

发布新版本时同步更新根 `plugin.json`、Desktop 和两个 Go 入口的版本。发布检查见 [发布指南](../../docs/public/release.md)。

```bash
codex plugin remove suxuan@suxuan-local
codex plugin marketplace remove suxuan-local
```

这些操作针对执行命令时的 Codex 配置目录。卸载后重新加载 Codex，使 Skill 和 MCP 从当前客户端移除。

## 自动回传的配置边界

普通安装可派发任务、查询状态和读取结果。自动通知依赖额外的、经操作者核实的原 Codex 宿主配置。Hub 的 `--codex-return-config` 或 `SUXUAN_CODEX_RETURN_CONFIG` 指向本机 JSON 文件。

```json
{
  "profile_ref": "codex-desktop-local",
  "endpoint": "unix:///absolute/path/to/original-host.sock",
  "codex_home": "/absolute/path/to/codex-home",
  "server_version": "0.154.0",
  "thread_ids": ["<verified original thread UUID>"]
}
```

这是 Unix 上的显式配置实验能力。操作者必须确认 endpoint 和 thread IDs 属于原会话宿主。配置文件和 socket 必须属于当前用户，配置文件及其直接父目录禁止 group/other 写入。配置缺失或 Windows 运行时会报告查询模式。Desktop/CLI 宿主自动发现和真实 Desktop 自动继续仍需要单独验收。插件安装状态可用 `codex plugin list --json` 检查，任务的 `return_delivery` 给出实际回传能力和状态。

平台包采用根 `plugin.json` 和 `mcp.json`。MCP `command` 使用包内相对路径 `./bin/suxuan-mcp`，由 Codex 解析到安装目录。Codex 0.154.0 的 portable manifest 要求命令为裸可执行名或受包根目录约束的 `./` 路径，直接把 `${PLUGIN_ROOT}` 放在 `command` 中会被拒绝。路径含空格的安装需要实际客户端连接验证。 [插件格式](https://developers.openai.com/codex/plugins/build) · [本机 MCP](https://developers.openai.com/plugins/deploy/desktop-only)
