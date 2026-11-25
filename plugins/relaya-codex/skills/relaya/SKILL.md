---
name: relaya
description: 通过 RelayA 向其他成员或其电脑派发任务，查询、等待或取消已有 RelayA 任务，以及处理 RelayA 结果通知。用户要求跨成员交接、指定 RelayA 任务或收到其通知时使用。普通本地开发和本地子智能体协作沿用当前项目流程。
---

## 触发范围

仅在用户要求跨成员交接工作、操作已有 RelayA 任务，或收到 RelayA 结果通知时调用这些 MCP 工具。按当前请求选择新派发、查询、等待、取消或读取结果的路径。本地改代码、运行测试、让本地子智能体审查等请求继续在当前项目完成。

本机 RelayA Desktop 需要运行。Hub 未运行时提示启动 Desktop，保留具体连接错误。连接中断后继续跟进原 `task_id`，Hub 负责投递与通知重试。

## 新派发

1. 用 `team_profile` 确认本机 Hub，用 `team_members` 找到目标的 `person_id`、在线状态和 `can_receive_tasks`。同名且无法区分时澄清目标。成员离线或暂时无法接单时，说明当前状态及返回原因。是否已被对方拒绝，以任务 `status=rejected` 为准。
2. 写成接收方能独立执行的任务，包含目标、必要背景与已尝试事项、执行约束、输出和验收标准。接收方在 Desktop 选择自己的项目目录与执行 Agent。`team_agents` 只列本机 Agent，远端 `preferred_agent_id` 需要已知属于目标成员的精确 ID。需要约束 Provider 时，`preferred_provider` 可用 `codex` 或 `claude`。
3. 为本次业务交接生成稳定的 `idempotency_key`，保存完整输入，再调用 `team_delegate`。成功后保存 `task_id`。派发响应丢失时，在同一原聊天内用原 key 和完全相同的输入恢复。幂等范围包含原聊天，换聊天后用已知 `task_id` 或 `team_tasks` 找已有任务。
4. 创建响应的 `return_delivery.mode` 说明 `automatic` 或 `query_only` 能力。按返回的 `reason` 说明限制。用户只要求派发时，报告任务 ID 和当前状态即可。用户要求等待时继续下面的等待路径。

下面是带附件和验收标准的调用示例。替换目标 ID、当前业务的唯一标识及真实文件路径，按本次请求调整内容。

```json
{
  "target_person_id": "<team_members 返回的 person_id>",
  "idempotency_key": "release-review-<本次业务唯一标识>",
  "title": "核对首发清单",
  "description": "在接收方选择的 RelayA 仓库中，只读核对附件中的首发清单与实际构建脚本。范围为 macOS arm64、macOS x64、Windows x64，检查构建、签名和发布步骤。把发现作为结果返回。",
  "context_summary": "发送方已验证 macOS arm64 目录包，Windows 当前只做过交叉编译。需接收方核对其余覆盖范围及清单缺项。",
  "expected_output": "返回中文摘要和 Markdown 报告文件。每个平台分别列出已覆盖步骤、缺项和对应脚本路径作为依据，标明实际验证与静态检查的范围。",
  "context_items": [
    {
      "id": "release-checklist",
      "ordinal": 0,
      "kind": "artifact",
      "title": "首发清单",
      "metadata": {
        "path": "/absolute/path/release-checklist.md",
        "name": "release-checklist.md",
        "mime_type": "text/markdown"
      }
    }
  ]
}
```

附件使用 `kind: "artifact"` 和 `metadata.path`，路径指向发送方有权发送的现有本地文件。Hub 负责登记、传输和校验。登记或文件读取失败时保留错误并修正实际输入，按已有业务状态决定后续。

## 查询、等待或取消已有任务

- 查询时，有 ID 直接用 `team_task`。缺少 ID 时用 `team_tasks({"mailbox":"sent"})` 或 `team_tasks({"mailbox":"inbox"})` 定位，必要时翻页并核对收发人、标题和时间。仍有歧义时澄清具体任务。
- 等待时，连续使用有界的 `team_task_wait`，结合 `team_task` 检查状态，直到用户要求的目标或实质阻塞。`timeout_seconds` 默认 30，最大 600。`timed_out=true` 后继续查询原任务。`completed=true` 表示进入任意终态，需读取 `task.status` 判断结果。
- 取消时，用 `team_task_cancel` 操作本机发起的指定任务，按响应报告状态。已投递任务可能先返回 `cancel_requested_at`，跟进到确认取消或其他实际终态。权限或状态冲突时重新读取任务并说明当前情况。

任务执行看 `task.status`，包括 `queued`、`pending_acceptance`、`accepted`、`starting`、`running` 和终态 `completed`、`failed`、`rejected`、`cancelled`。查询响应的 `return_delivery.state` 描述结果通知投递。该处的 `queued` 表示 Codex 队列已接收通知，`retrieved` 表示原聊天已确认消费该结果版本。按这两个字段各自报告进度。

## 收到结果通知或读取终态

1. 用通知中的 `task_id` 调用 `team_task`，以当前 `status` 和 `revision` 为准。旧通知到达时任务可能已重试运行，此时继续跟进当前任务。记录已处理的任务及终态版本，同一版本的重复通知继续核对状态，保持后续工作幂等。
2. 读取 `outcome.summary`、结果项和失败信息，对照原请求的输出与验收标准检查完整性。`failed`、`rejected`、`cancelled` 按实际结果汇报。即使状态是 `completed`，仍需核对所需文件和内容，明确指出缺失项。
3. 所需文件从 `outcome.artifacts` 取得 `artifact_id`，调用 `team_result_fetch`，再读取返回的本地 `path`。文件尚在传输时刷新任务状态并有界重取。缺文件或导出失败时报告缺口与错误，保留任务以便恢复。SHA 或完整性校验失败时，保留具体错误，按实质阻塞结束本次重取，待文件恢复后再读，结果验收与后续工作完成状态保持待完成。
4. 成功读到当前终态及所需文件后，确认 `return_delivery.can_acknowledge=true`，并核对其 `terminal_revision` 对应当前终态版本，再用该次查询返回的 `task_id`、`notification_id`、`terminal_revision` 调用 `team_result_ack`。查询或文件读取失败时先恢复读取。ACK 响应丢失可复用同一组标识确认。按原用户请求继续处理已验证的结果，并报告后续工作的实际完成情况。
