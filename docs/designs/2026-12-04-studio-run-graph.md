---
doc_type: design
title: "Studio 不可变 Run 依赖图与原子调度"
status: APPROVED
created_at: 2026-12-04
updated_at: 2026-12-04
related_steps:
  - ../steps/2026-12-04-studio-run-graph-step-01.md
---

本审核稿已批准实施，采用新数据结构。

# Suxuan Studio 多智能体编排目标架构设计（去 Plan 化第一性原理方案）

本设计抛开历史包袱与改造工作量限制，从第一性原理重构 [RelayA（素弦）](https://github.com/RyzeAngler/RelayA) 本地 `suxuan-studio` 的多智能体编排内核。核心目标只有一句话：**彻底移除 `Plan` 概念与多余状态机，用“不可变依赖拓扑 + 数据库原子认领 + 纯只读前端投影”重建一套极简、无锁冲突、崩溃可恢复的确定性协作引擎。**

## 一、核心设计公理（三条不可违背的边界）

1. **只有一个可变状态源：`Turn`**
   用户输入解析出的协作关系是一张**不可变有向无环图（`RunGraph`）**，图中的每个节点就是一个 `Turn`（单个 Agent 的一次执行轮次），边代表显式的前后依赖。`Run` 本身**不落库独立状态**，其整体状态（运行中 / 已完成 / 部分失败 / 已取消）完全由图内所有 `Turn` 的状态实时聚合推导。这从数学上消灭了旧架构 plan\_scheduler.go 中“Plan 已暂停但节点仍在跑”的状态撕裂。
2. **输入解析与运行调度彻底解耦**
   解析用户输入生成依赖图是一个**无 I/O、无副作用的纯函数**（`InputParser`）；调度器（`TurnDispatcher`）只认依赖边和 `Turn` 状态，不关心拓扑来自 `@mention` 语法、串并行表达还是 Host 路由结果。
3. **前端图形区域是运行态只读投影，不是画布编辑器**
   前端不维护任何“计划草稿”或独立画布状态机，只订阅 `run.created`（不可变拓扑）与 `turn.updated`（节点状态流），通过确定性自动布局实时渲染“谁依赖谁、当前跑到哪一步”。

---

## 二、统一领域词汇表（Ubiquitous Language）

| 废弃的旧概念（彻底删除） | 新领域概念 | 职责与生命周期 |
| :--- | :--- | :--- |
| `Plan` / `dag.json` 可变计划 | `Run` + 不可变 `RunGraph` | 绑定到一次用户消息提交，包含不可变的节点清单与依赖边 |
| `PlanScheduler` | `TurnDispatcher` | 无大锁、基于数据库原子认领的确定性拓扑派发器 |
| `PlanStatus` / `PlanStatusPaused` | **删除**（改为 `Run.DerivedStatus()`） | 纯计算属性，由 `Turns` 状态聚合得出，禁止持久化 |
| `PlanNode` | `Turn` | 唯一的执行与状态实体，直接关联 `agent_id`、`message_id` 与产物路径 |
| 规划画布（Planning Canvas） | 依赖视图（Dependency View） | 顶部可展开的只读拓扑投影，点击节点直接定位到对应消息或运行窗口 |

---

## 三、四组件目标架构

将原先耦合在 room\_orchestrator.go、plan\_scheduler.go 与 room\_turn.go 中的逻辑拆解为四个单一职责组件：

| 组件 | 职责 | 并发与状态模型 |
| :--- | :--- | :--- |
| `InputParser` | 将用户输入与房间配置解析为 `RunSpec`（`TurnSpec[]` + `Edge[]`），执行 Kahn 拓扑校验防环 | 纯函数，零锁、零 I/O |
| `StudioStore` | 封装 `studio.db` 的单写多读双连接池（`WriterDB` + `ReaderDB`），提供原子建图、原子认领就绪 Turn、级联跳过失败下游 | SQLite WAL + `_txlock=immediate` 保证写入串行与读高并发 |
| `TurnDispatcher` | 接收 `RunCreated` / `TurnFinished` 信号，调用 `ClaimReadyTurns` 批量原子认领就绪节点，在锁外投递给执行池 | 无跨 I/O 互斥锁，幂等可重入 |
| `TurnRunner` | 执行单个 `Turn`：前置登记取消句柄 → 工作区准备 → CLI/PTY 驱动 → Host `finish()` 钩子 → 落库终态并唤醒 `TurnDispatcher` | 每 Turn 独立 goroutine + `CancelRegistry` |

---

## 四、领域模型与 SQLite Schema 设计

### 1. 精简后的 Go 领域模型

```go
type TurnStatus string

const (
	TurnPending   TurnStatus = "pending"   // 等待上游依赖完成
	TurnQueued    TurnStatus = "queued"    // 已被调度器原子认领，等待工作槽
	TurnRunning   TurnStatus = "running"   // CLI/Agent 正在执行
	TurnCompleted TurnStatus = "completed" // 正常完成
	TurnFailed    TurnStatus = "failed"    // 执行失败
	TurnCancelled TurnStatus = "cancelled" // 用户主动取消
	TurnSkipped   TurnStatus = "skipped"   // 因上游失败/取消自动跳过
)

type Run struct {
	ID              string
	RoomID          string
	SessionID       string
	TriggerMsgID    string
	CreatedAt       time.Time
	Turns           []Turn
	Edges           []TurnEdge // 不可变依赖边：FromTurnID -> ToTurnID
}

type TurnEdge struct {
	FromTurnID string // 上游依赖节点
	ToTurnID   string // 下游被阻塞节点
}

type Turn struct {
	ID          string
	RunID       string
	AgentID     string
	MessageID   string
	Status      TurnStatus
	BlockedBy   string // 仅在 TurnSkipped 时记录导致跳过的上游 TurnID
	ErrorText   string
	StartedAt   *time.Time
	FinishedAt  *time.Time
}

// DerivedStatus 为纯派生计算，绝不落库
func (r Run) DerivedStatus() string {
	var running, pending, failed, cancelled int
	for _, t := range r.Turns {
		switch t.Status {
		case TurnQueued, TurnRunning:
			running++
		case TurnPending:
			pending++
		case TurnFailed:
			failed++
		case TurnCancelled:
			cancelled++
		}
	}
	if running > 0 || pending > 0 {
		return "running"
	}
	if failed > 0 {
		return "failed"
	}
	if cancelled > 0 {
		return "cancelled"
	}
	return "completed"
}
```

### 2. SQLite 表结构与原子认领 SQL

彻底移除 `plans` 表，所有运行与拓扑信息收敛到三张极简表（配合 connection.go 拆分 `WriterDB` 与 `ReaderDB`）：

```sql
CREATE TABLE runs (
    id              TEXT PRIMARY KEY,
    room_id         TEXT NOT NULL,
    session_id      TEXT NOT NULL,
    trigger_msg_id  TEXT NOT NULL UNIQUE, -- 天然防重复提交幂等
    created_at      INTEGER NOT NULL
);

CREATE TABLE turns (
    id              TEXT PRIMARY KEY,
    run_id          TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    agent_id        TEXT NOT NULL,
    message_id      TEXT NOT NULL,
    status          TEXT NOT NULL CHECK (status IN ('pending','queued','running','completed','failed','cancelled','skipped')),
    blocked_by      TEXT NOT NULL DEFAULT '',
    error_text      TEXT NOT NULL DEFAULT '',
    started_at      INTEGER,
    finished_at     INTEGER
);

CREATE TABLE turn_edges (
    run_id          TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    from_turn_id    TEXT NOT NULL REFERENCES turns(id) ON DELETE CASCADE,
    to_turn_id      TEXT NOT NULL REFERENCES turns(id) ON DELETE CASCADE,
    PRIMARY KEY (run_id, from_turn_id, to_turn_id)
);

CREATE INDEX idx_turns_run_status ON turns(run_id, status);
CREATE INDEX idx_edges_to ON turn_edges(run_id, to_turn_id);
```

**原子认领就绪节点（单条事务内完成，彻底取代旧的循环 `SavePlan`）：**

```sql
-- 在 WriterDB 事务中执行：找出所有上游均已 completed 的 pending 节点，一次性翻转为 queued 并返回
UPDATE turns
SET status = 'queued'
WHERE run_id = ?
  AND status = 'pending'
  AND NOT EXISTS (
      SELECT 1
      FROM turn_edges e
      JOIN turns parent ON parent.id = e.from_turn_id
      WHERE e.run_id = turns.run_id
        AND e.to_turn_id = turns.id
        AND parent.status <> 'completed'
  )
RETURNING id, agent_id, message_id;
```

**上游失败/取消时的级联跳过（无需 `Paused` 中间态）：**

当上游 `Turn A` 变为 `failed` 或 `cancelled` 时，在同一个写事务中用递归 CTE 找出所有可达的下游 `pending` 节点，一次性标记为 `skipped` 并写入 `blocked_by = turnA.id`。其他与 `Turn A` 无依赖关系的并行分支不受任何影响，继续正常跑完。

---

## 五、端到端执行与并发控制流

### 1. 用户提交消息（无全局大锁）

1. `InputParser.Parse(room, input)` 纯函数解析依赖图并校验无环，产出 `RunSpec`。
2. `StudioStore.CreateRunAtomic(ctx, userMsg, runSpec)` 在**单次 SQLite 写事务**中同时写入用户消息、`runs`、`turns`、`turn_edges` 以及占位回复消息。
3. 事务提交后（无锁），通过事件总线发布 `run.created`（携带完整不可变拓扑），并调用 `TurnDispatcher.Advance(ctx, run.ID)`。

### 2. `TurnDispatcher.Advance(ctx, runID)`（完全幂等）

1. 调用 `StudioStore.ClaimReadyTurns(ctx, runID)` 获取本次原子认领的 `[]Turn`（状态已在 DB 中变为 `queued`）。
2. 若返回为空，直接结束（幂等，重复调用零副作用）。
3. 锁外逐个向 `TurnRunner` 工作池提交任务并发布 `turn.updated (queued)`；若提交时工作池已关闭，将对应 Turn 标记为 `failed` 并广播终态。

### 3. `TurnRunner.Execute(turn)`（零取消盲区 + 可靠终态）

1. **最先登记取消句柄**：在 `Git.Snapshot`、目录准备或任何 I/O 之前，将 `cancelFunc` 写入 `CancelRegistry[turn.ID]`，并通过 `defer` 清理。
2. **修正 `defer` 释放顺序**：先 `defer unlockWorkspace()`，再 `defer releaseResources()`，保证 LIFO 顺序下先释放底层资源再解锁工作区。
3. **终态落库与广播隔离取消上下文**：执行结束后，使用 `termCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)` 更新 `turns.status`（若失败则同时级联跳过下游），广播 `turn.updated`（确保前端绝不漏收终止事件），最后再次调用 `TurnDispatcher.Advance(termCtx, turn.RunID)` 唤醒下游。

### 4. 进程崩溃启动自愈

`suxuan-studio` 启动时执行一次 `ReconcileInterruptedTurns()`：将遗留在 `queued` 或 `running` 状态的孤儿 Turn 标记为 `failed`（`error_text = "studio process restarted"`），并级联跳过其下游 `pending` 节点。无需任何额外恢复状态机。

---

## 六、前端依赖视图的极简投影契约

前端彻底删除 `Plan` 相关类型、草稿状态与确认流，只需消费两类 SSE 事件：

| SSE 事件 | 载荷 | 前端行为 |
| :--- | :--- | :--- |
| `run.created` | `{ run_id, trigger_msg_id, turns: [...], edges: [...] }` | 在聊天区顶部渲染/更新横向依赖条，按 `edges` 自动计算分层拓扑布局 |
| `turn.updated` | `{ run_id, turn_id, status, blocked_by, error_text, metrics }` | 原地更新对应节点状态色与耗时指标；整体 Run 状态直接前端聚合计算 |

**交互收口**：顶部依赖条默认单行紧凑展示关键节点进度，点击展开依赖拓扑图，点击任意节点直接滚动定位到该 Agent 的回复消息或打开其 `运行窗口`（PTY），**不提供节点拖拽编辑或保存按钮**。

---

## 七、现有代码清理与目录迁移清单

| 现有文件 / 目录 | 处理方式 | 说明 |
| :--- | :--- | :--- |
| studio/application/plan\_scheduler.go | **整文件删除** | 由 `input_parser.go` + `turn_dispatcher.go` 替代 |
| studio/application/room\_orchestrator.go | **大幅瘦身** | 退化为薄应用服务 `RoomService`：校验请求 → 调 `InputParser` → 原子落库 → 触发 `TurnDispatcher` |
| studio/application/room\_turn.go | **重构为 `turn_runner.go`** | 补齐前置 `CancelRegistry`、正确 `defer` 顺序与 `WithoutCancel` 终态广播 |
| studio/infrastructure/sqlite/connection.go | **升级为双连接池** | 拆分 `WriterDB`（1 连接）与 `ReaderDB`（多只读连接），加 `synchronous = NORMAL` |
| 会话目录下 `dag.json` | **移除作为状态源** | 若需导出留档，改为 Run 结束时单向导出快照，禁止反向读取驱动调度 |

---

## 八、直接贴入 `AGENTS.md` 的领域建模防回归条款

将以下段落加入仓库根目录的 `AGENTS.md`，防止 Codex 或其他 AI Agent 后续把 `Plan` 概念重新带回代码库：

```markdown
## Studio Orchestration Domain Guardrails (Mandatory)

1. **No `Plan` / `Planner` Concept**: Never introduce `Plan`, `PlanScheduler`, `PlanStatus`, plan-approval workflows, or editable workflow canvases in `suxuan-studio`.
2. **Ubiquitous Language**:
   - A single user submission creates one immutable `Run` containing a dependency graph (`runs`, `turns`, `turn_edges`).
   - `Turn` is the ONLY mutable execution state entity (`pending | queued | running | completed | failed | cancelled | skipped`).
   - Overall `Run` status MUST be derived from its `Turn`s and MUST NOT be stored as an independent mutable status column.
3. **Atomic Dispatch & Lock Discipline**:
   - Ready turns MUST be claimed atomically via SQLite (`ClaimReadyTurns`) in a single write transaction; never hold in-memory mutexes across database I/O, CLI/PTY execution, or event bus publishing.
   - Upstream failures/cancellations MUST atomically mark transitive downstream `pending` turns as `skipped` (with `blocked_by`), never leaving a run in a `paused` limbo state.
4. **Frontend Dependency View**:
   - The UI graph is strictly a read-only runtime projection of `Run` (`turns` + `edges`). Do not add graph-editing, node-creation, or plan-confirmation UI.
```
