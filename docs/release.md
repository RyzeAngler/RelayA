# 发布与安装包

我们按本页执行 macOS DMG 和 Windows 安装程序的构建、发布、安装和升级流程。

## 1. 发布前提

构建机需要：

- Go 1.26 或更高；
- Node.js 22 或更高；
- npm；
- 对应平台的 Electron Builder 运行环境。

这些工具仅用于构建发布包，不属于安装包运行时依赖。

Windows 安装包在 Windows CI Runner 或 Windows 主机生成；macOS 包在 macOS Runner 生成。跨平台构建可能受 Electron 原生依赖、签名和平台工具限制，本地试验产物不作为正式发布包。

## 2. 版本准备

发布前确认以下版本一致：

- `desktop/package.json` 的 Electron 应用版本；
- `src/frontend/package.json` 的前端包版本；
- `src/backend/cmd/relay-hub/main.go` 的 Hub `buildVersion`；
- `src/backend/cmd/relay-mcp/main.go` 的 MCP `buildVersion`；
- `plugins/relaya-codex/plugin.json` 的插件版本；
- `CHANGELOG.md` 对应版本记录。

当前版本号还没有集中到单一配置文件，修改版本时必须同步检查上述位置。

## 3. 本地构建

安装依赖：

```bash
make deps
make frontend-deps
make desktop-deps
```

生成 macOS arm64 和 x64 DMG：

```bash
make package-mac
```

只生成 Apple Silicon：

```bash
make package-mac RELAYA_MAC_ARCHES=arm64
```

Windows x64：

```powershell
make package-windows
```

也可以直接调用脚本：

```bash
npm --prefix desktop run package -- --platform mac --arch arm64,x64
npm --prefix desktop run package -- --platform windows --arch x64
```

脚本会依次：

1. 构建 React 前端；
2. 为目标平台和架构交叉编译 `relay-hub`、`relay-mcp`；
3. 将临时二进制放入 `desktop/resources/`；
4. 复用 MCP 二进制生成匹配架构的本地 Codex marketplace，打包 Skill 和 manifest；
5. 调用 electron-builder 生成安装包。

产物写入 `release/`，临时的 `desktop/resources/`、`dist/`、`bin/` 和依赖目录都被 Git 忽略，不得提交。

如果 Electron 下载较慢，可在构建环境设置镜像：

```bash
ELECTRON_MIRROR=https://npmmirror.com/mirrors/electron/ make package-mac
```

## 4. 发布前检查

每个平台至少执行以下检查：

```bash
make test
make build

cd src/frontend
npm run test
npm run build
```

安装包冒烟测试：

1. 在干净系统环境安装；
2. 启动 Desktop，确认 Hub 能正常启动；
3. 设置身份和局域网口令；
4. 点击原生菜单 **RelayA → 安装 RelayA 到 Codex…** 安装插件，或为其他 MCP Client 配置安装包内 `relay-mcp`；
5. 确认 `team_profile` 能返回；
6. 用另一台电脑完成一次真实任务投递、接受、执行和结果回传；
7. 关闭并重新启动应用，确认数据仍在；
8. 升级到新版本，确认用户数据没有被安装目录覆盖。

Codex 插件发布前还需使用独立临时 `CODEX_HOME` 检查安装、启用、重复安装、升级和卸载。用目标 Codex 加载 Skill 和 MCP inventory，再实际调用 `team_profile`。安装路径包含空格时也需检查。macOS 与 Windows 包都必须保留 `codex-plugin/.agents/plugins/marketplace.json`、`.relaya-marketplace.json` 和匹配平台的原生 bridge。安装格式、原生执行、原宿主自动回传分别记录验收结果。操作命令见 [插件说明](../plugins/relaya-codex/README.md)。

本机安装器和打包回归使用以下命令，CI quality 阶段也会执行。

```bash
npm --prefix desktop test
node --test tests/scripts/package-codex-plugin.test.mjs
```

首版 schema 发生变化时，升级测试前必须使用全新的用户数据目录，或先备份并移走旧的 `data/` 目录。当前版本会明确拒绝旧 schema，不会自动迁移或删除旧任务数据。

可选地生成校验文件：

```bash
shasum -a 256 release/* > release/SHA256SUMS
```

## 5. CI 发布

`.github/workflows/desktop-release.yml` 包含 Go/前端质量门禁、macOS/Windows 构建任务和 GitHub Release 发布任务。质量门禁通过后才允许 release job 发布；推送 `v*` 标签后，CI 会构建 DMG/EXE、上传构建 Artifact，并将安装包自动附加到对应的 GitHub Release。手动触发 workflow 只执行质量检查和构建，不自动创建 Release。

发布顺序：

1. 更新版本号、CHANGELOG 和文档；
2. 在本地运行测试和构建；
3. 创建并推送 `vMAJOR.MINOR.PATCH` 标签；
4. 等待 macOS/Windows CI 和 Release 发布任务成功；
5. 从 GitHub Release 下载安装包做冒烟测试；
6. 记录已知限制和不兼容变化。

当前 RelayA macOS 包明确跳过 Apple 代码签名和公证，安装者需要在本机安全设置中自行允许运行。该选择不影响 RelayA 的运行逻辑，但不应把这类产物标记为已通过 Gatekeeper 的正式发布包。

## 6. 安装包运行时

Electron 启动时会：

1. 创建当前用户的数据目录；
2. 分配一个本机回环 HTTP 端口；
3. 启动同一安装包内的 `relay-hub`；
4. 等待 `/api/v1/health` 成功；
5. 打开 React Desktop 页面。

Codex 插件安装后，由 Codex 启动插件 cache 内的 `relay-mcp`。其他 MCP Client 按配置启动安装包内的 `relay-mcp`。macOS 默认寻找与 Desktop 相同用户数据目录中的 `data/relaya.sock`；Windows 默认连接当前用户的 `\\.\pipe\relaya-hub`。因此安装包 MCP 配置不应指向源码目录或开发环境 `var/`。

## 7. 升级和卸载

升级只替换应用安装目录，用户数据保存在系统用户目录，不被安装程序覆盖。卸载应用不自动删除用户数据。彻底清理时，先退出 RelayA 并备份，再处理操作系统用户数据目录中的 `data/`。

仓库禁止提交 `release/` 中的 DMG/EXE、`desktop/resources/` 中的临时二进制和 `var/` 中的开发数据库。
