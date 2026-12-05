---
doc_type: step
title: "Studio Run 调度重构与验证"
status: VERIFIED
design_ref: "../designs/2026-12-04-studio-run-graph.md"
step_id: "step-01"
created_at: 2026-12-04
updated_at: 2026-12-04
---

# Studio Run 调度重构与验证

本阶段按[已批准的审核稿](../designs/2026-12-04-studio-run-graph.md)更换 Studio 的提交、调度、恢复和展示路径。用户授权直接采用新结构。服务用空库创建当前 schema，若指定的数据库结构不匹配，启动会报错并保留原文件。

## 实现

| 入口 | 行为 |
| --- | --- |
| [输入解析](../../src/backend/studio/application/input_parser.go)与[房间服务](../../src/backend/studio/application/room_service.go) | 单成员任务、并行点名和显式交接生成依赖图。需要主持人时，在独立原生会话取得分工，再校验成员、路径和有向无环图。相同提交标识可重试，更改请求内容返回冲突。 |
| [SQLite 写入](../../src/backend/studio/infrastructure/outbound/sqlite/runs_repo.go)与[轮次事务](../../src/backend/studio/infrastructure/outbound/sqlite/turns_repo.go) | 用户消息、占位回复、Run、Turn 和边一次提交。单写连接原子认领就绪轮次，多个只读连接读取 WAL 快照。终态事务同时更新回复，并给被跳过的后代写入阻断它的 Turn ID。 |
| [调度器](../../src/backend/studio/application/turn_dispatcher.go)与[执行器](../../src/backend/studio/application/turn_runner.go) | 同一成员排队，不同成员可并行。认领后、执行前也可取消。执行器在准备目录和 Git 快照前登记取消句柄。写终态时使用独立的三秒上下文，提交后再广播并唤醒下游。 |
| [会话文件](../../src/backend/studio/infrastructure/outbound/sessionfiles/) | 依赖边只存在于 SQLite。共享记忆、交付文件和 SHA-256 校验继续使用会话目录；交付验证失败会阻断依赖它的工作。 |
| [REST](../../src/backend/studio/infrastructure/inbound/restapi/run_handlers.go)与[依赖视图](../../src/frontend/src/features/studio/DependencyView.tsx) | 发送即调度。聊天区上方显示运行进度，展开后按依赖分层。点击节点定位回复，通过回复打开交付文件。SSE 更新轮次，断线重连时从快照恢复。 |

原有计划表、草稿确认 API、可编辑画布、调度器和 `dag.json` 的读写路径已移除。Run 的状态直接从 Turn 计算。成员徽标也按当前会话的 Turn 推导。

## 验证范围

| 场景 | 证据与观察 |
| --- | --- |
| 事务与并发 | `TestAtomicRunCreationAndIdempotentReplay`、`TestConcurrentClaimsAndTransitiveFailure` 和 `TestReaderPoolRetainsWALSnapshotDuringImmediateWrite` 覆盖原子建图、重复认领及同时读写。 |
| 失败与取消 | `TestCancelAfterAtomicClaimBeforeWorkerRegistration` 覆盖工作池登记前取消。 `TestTerminalReplyFailureRollsBackTurnAndCascade` 覆盖终态回复写失败时整笔回滚。 `TestInvalidDeliveryFailsTurnAndSkipsReader` 使用驱动夹具产出格式错误的文件，验证读取方未启动。 |
| 旧库保护 | `TestOpenPreservesPreviousWorkspaceAndPendingWAL` 和 `TestOpenRejectsOldSchemaBeforeChangingDatabase` 验证拒绝旧结构后主库、未提交到主文件的 WAL 数据仍可查。 |
| 服务异常退出 | `TestStudioCrashReconcilesRunAndSkipsOnlyItsDependents` 启动真实 Studio 子进程和受控 Node 适配器，将 Studio 强制终止，再对同一数据库重启。已运行及已入队的轮次记为失败，下游记为跳过，占位回复同步更新。 `TestReconcileFailsOrphansAndResumesUnclaimedRuns` 另外验证可继续派发的独立分支。 |
| 文件交接 | `TestSessionFileHandoffAcrossMembersAndNativeTurns` 以临时项目和受控驱动走两成员交接、原生会话续轮、文件完整性验证和产物读取。 |
| 真实 Codex CLI | 临时配置连接本地模型夹具。双终端可在轮次运行时接入、断开、重新接入，原生终端输入可回到同一聊天室，拒绝审批后子进程回收。另测非 Git 项目创建、运行及恢复终端。 |
| Electron 界面 | 在实际 Electron 窗口使用受控 REST/SSE 数据验证并行分支和串行交接。串行用例检查从 A 到 B 的箭头、左右顺序，点击 B 后焦点准确落在 B 的回复。附件用例打开第二份文件并比对其 JSON 原文。见[检查结果](../assets/steps/2026-12-04-studio-run-graph/checks.json)、[依赖视图](../assets/steps/2026-12-04-studio-run-graph/run-dependencies.png)和[附件预览](../assets/steps/2026-12-04-studio-run-graph/run-second-attachment.png)。 |

## 实际执行命令

在仓库根目录完成以下检查。全仓 Go 竞态测试有 53 个含测试的包通过，另有 39 个包没有测试文件。静态检查、Studio 二进制构建和带 `studio_live` 标签的测试编译均退出 0。

```sh
go test -count=1 -race -timeout 4m ./...
go vet ./...
go test -run '^$' -tags studio_live ./tests/backend/studio/restapi
go build -o /tmp/suxuan-run-graph-qa ./src/backend/cmd/suxuan-studio
```

用上述二进制运行两个原生 CLI 检查。第一项使用本机安装的 Codex 可执行文件，第二项由脚本自行发现 CLI。两项均退出 0。临时配置、项目和数据库与用户工作区隔离，模型响应由本地 HTTP 服务提供。

```sh
node tests/scripts/studio-codex-terminal-smoke.mjs /tmp/suxuan-run-graph-qa "$HOME/.local/bin/codex"
node tests/backend/studio/non-git-smoke/smoke.mjs /tmp/suxuan-run-graph-qa
```

前端 Vitest 通过 26 个文件中的全部 85 项。桌面测试 39 项、脚本测试 12 项全部通过。Go 与前端格式检查、前端测试类型检查和 Git 差异空白检查均通过。

```sh
npm --prefix src/frontend test
./src/frontend/node_modules/.bin/tsc -p src/frontend/tsconfig.test.json --noEmit
make test-desktop test-scripts
make fmt-check
git diff --check
```

在 `src/frontend/` 执行以下命令完成生产构建及 Electron 界面检查。33 项通过，渲染进程控制台错误为零。

```sh
npm run build
node scripts/run-electron.mjs verify-ui
```

## 验证边界

本轮在 macOS 源码工作区验证。使用真实云端模型的 Codex → Antigravity 双成员测试仅检查编译，未执行。本轮未制作或安装 macOS、Windows 分发包。

## 验收文件与公开说明

首次运行 Electron 验收时沿用了历史截图输出目录。已从运行前的本机 Git 快照恢复该目录，逐文件核对 28 项，文件名及内容哈希均一致。界面验收脚本默认输出到每次运行独立的临时目录。

工作台入口、使用说明、架构约束及接口用法已同步到 [README](../../README.md)、[用户指南](../public/user-guide.md)、[架构说明](../public/architecture.md)、[适配器说明](../public/adapter-plugins.md)和 [REST API](../public/desktop-rest-api.md)。
