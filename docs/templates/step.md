---
doc_type: step
title: "<阶段名称>"
status: PLANNED # PLANNED | IN_PROGRESS | VERIFIED | BLOCKED
design_ref: "../designs/<YYYY-MM-DD-slug>.md"
step_id: "step-01"
created_at: YYYY-MM-DD
updated_at: YYYY-MM-DD
---

# <阶段名称>

## 1. 本阶段范围与前置条件 (Scope & Prerequisites)

- **关联设计**：引用经用户批准（`APPROVED`）的设计文档及对应章节。
- **本阶段目标**：简述本步骤要交付的可运行最小闭环。
- **前置条件**：依赖哪些前置 Step 已达到 `VERIFIED`。

## 2. 变更模块与文件清单 (Touched Modules & Files)

| 模块 / 层级 | 文件路径 | 变更说明 |
| --- | --- | --- |
| 示例 | `src/backend/...` | ... |

## 3. 实施记录与关键决策 (Implementation Log)

- 记录实施过程中的关键调整、接口对齐细节或遇到的问题。
- 截图、对比图或自动化测试产物必须存放在 `docs/assets/steps/<slug>/`，严禁放在 `docs/steps/` 内。

## 4. 验证命令与真实证据 (Verification Commands & Evidence)

> **诚实原则**：只记录在当前代码状态下实际执行并通过的命令与真实输出；严禁把单元测试、Mock 或 Fixture 验证写成真实端到端/跨平台通过。

```bash
# 示例验证命令
```

- **执行结果摘要**：
  - `[PASS / FAIL]` 命令 1：真实观察到的结果、用例数、退出码。

## 5. 未验证边界与已知限制 (Unverified Boundaries)

- 明确列出本阶段仍依赖 Mock/Fixture、未真机/未跨进程/未打包验证的范围。

## 6. 公开文档同步检查 (Public Docs Sync Checklist)

- [ ] 是否新增或改变了用户可见功能、CLI 命令、目录/环境变量或 REST API？
- [ ] 若是，已同步更新 `docs/public/` 中对应的公开文档，且仅写入已实测验证的能力。
