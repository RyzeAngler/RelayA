# Suxuan（素弦）文档治理规范与导航

本目录是 Suxuan（素弦）项目的唯一文档中心，按**职责与生命周期**分为设计审核、阶段执行、对外公开、静态资源与标准模板五大分区。无论人类开发者还是本地 AI 编码 Agent（Codex、Antigravity、DeepSeek Harness、Claude Code 等），新增或修改文档时都必须严格遵守本规范。

---

## 1. 目录结构与职责边界

| 目录 | 定位与受众 | 允许存放的文件 | 命名约定 |
| --- | --- | --- | --- |
| `docs/designs/` | **架构与交互设计区**（供用户审核拍板） | 仅 `.md` 文档 | `YYYY-MM-DD-<slug>.md` 或 `YYYY-MM-DD-<slug>/` |
| `docs/steps/` | **阶段执行与验收记录区**（追踪实现与 QA 证据） | 仅 `.md` 文档 | `YYYY-MM-DD-<slug>-step-<NN>.md` 或 `YYYY-MM-DD-<slug>/` |
| `docs/public/` | **项目公开展示区**（面向用户与贡献者，可随开源仓库公开） | 仅 `.md` 文档 | 稳定语义名（如 `user-guide.md`，不加日期前缀） |
| `docs/assets/` | **全项目文档静态资源区** | `.png` / `.jpg` / `.svg` / `.json` 检查产物等 | 按来源分入 `assets/public/`、`assets/designs/<slug>/`、`assets/steps/<slug>/` |
| `docs/templates/` | **三类文档标准模板** | `design.md`、`step.md`、`public.md` | 固定模板文件名 |

### 现有文档快速索引

#### 对外公开文档 (`docs/public/`)
- **首次使用路径**：
  1. [Suxuan 使用说明](public/user-guide.md)
  2. [CLI Adapter 插件开发与接入规范](public/adapter-plugins.md)
  3. [MCP 使用指南](public/mcp.md)
  4. [故障排查](public/troubleshooting.md)
- **源码开发路径**：
  1. [开发快速开始](public/quick-start.md)
  2. [开发与工程流程](public/development.md)
  3. [架构说明](public/architecture.md)
  4. [发布与安装包](public/release.md)
- **接口参考**：[Desktop REST API](public/desktop-rest-api.md)

#### 设计与阶段记录归档 (`docs/designs/` & `docs/steps/`)

- Studio 不可变依赖图与原子调度：[已批准的架构审核稿](designs/2026-12-04-studio-run-graph.md) · [重构与验收记录](steps/2026-12-04-studio-run-graph-step-01.md)。

---

## 2. 文档生命周期与审批门禁

```mermaid
flowchart LR
    D["需求讨论"] --> Design["docs/designs/<br/>status: IN_REVIEW"]
    Design -->|"用户明确批准"| Approved["status: APPROVED"]
    Approved --> Step["docs/steps/<br/>status: IN_PROGRESS -> VERIFIED"]
    Step -->|"仅提炼已实测能力"| Public["docs/public/<br/>更新公开文档"]
    Assets["docs/assets/{designs,steps,public}/"] -.->|"图片/截图/QA产物全程落盘于此"| Design & Step & Public
```

### 必须遵守的三条红线

1. **先设计审核，后编写业务代码**：凡涉及新功能、架构调整、数据库 Schema 变更或 UI 重构，必须先依据 [templates/design.md](templates/design.md) 在 `docs/designs/` 输出设计文档（`status: IN_REVIEW`），**获得用户明确批准并更新为 `APPROVED` 后，才允许修改 `src/` 或 `desktop/` 源码**。
2. **图文分离与相对路径引用**：`docs/designs/`、`docs/steps/` 和 `docs/public/` 内只允许存放 `.md` 文档；所有图片、设计样稿、截图和 JSON 检查产物必须存入 `docs/assets/` 对应子目录，并在 Markdown 中使用仓库内相对路径引用（禁止硬编码本机绝对路径）。
3. **诚实验收与公开文档纯净度**：
   - `docs/steps/` 必须如实记录实际跑过的命令、通过范围与未验证边界，**严禁把单元测试、Mock 或 Fixture 验证写成真机/跨进程端到端通过**。
   - `docs/public/` 只允许包含当前版本已实现且经验证的能力、配置和接口，**严禁将未实现规划、内部设计草稿或尚未验证的特性写入公开文档**。

---

## 3. 命名与模板使用规范

1. **设计文档** → 复制 [templates/design.md](templates/design.md)：
   - 存放于 `docs/designs/YYYY-MM-DD-<slug>.md`（单文件）或 `docs/designs/YYYY-MM-DD-<slug>/`（含交互清单等多份设计文档时）。
   - 必填 YAML Frontmatter：`doc_type: design`、`title`、`status`（`DRAFT | IN_REVIEW | APPROVED | SUPERSEDED`）、`created_at`、`updated_at`。
2. **阶段执行文档** → 复制 [templates/step.md](templates/step.md)：
   - 存放于 `docs/steps/YYYY-MM-DD-<slug>-step-<NN>.md` 或 `docs/steps/YYYY-MM-DD-<slug>/step-<NN>.md`。
   - 必填 YAML Frontmatter：`doc_type: step`、`title`、`status`（`PLANNED | IN_PROGRESS | VERIFIED | BLOCKED`）、`design_ref`、`step_id`。
3. **对外公开文档** → 复制 [templates/public.md](templates/public.md)：
   - 存放于 `docs/public/<topic>.md`（必要时同步更新仓库根目录 [README.md](../README.md) 索引）。
   - 必填 YAML Frontmatter：`doc_type: public`、`title`、`audience`（`user | developer | api`）、`last_verified_at`。

---

## 4. 多 Agent 通用文档规范提示词（可直接复制投喂）

当你启动 Codex、Antigravity、DeepSeek Harness、Claude Code 或其他本地 Agent 参与 Suxuan 开发时，可直接复制以下提示词作为系统约束或任务前置指令：

```text
【Suxuan 文档与开发协同强制规范】
在开始任何调研、设计或编码前，你必须先阅读仓库根目录的 AGENTS.md 和 docs/README.md，并严格遵守以下规则：

1. 文档分区职责：
   - docs/designs/：仅放待审或已审的设计文档（遵循 docs/templates/design.md），命名 YYYY-MM-DD-<slug>.md。
   - docs/steps/：仅放分阶段实施与 QA 验收记录（遵循 docs/templates/step.md），命名 YYYY-MM-DD-<slug>-step-<NN>.md。
   - docs/public/：仅放面向最终用户和贡献者的正式公开文档（遵循 docs/templates/public.md），使用稳定语义文件名。
   - docs/assets/：存放所有图片、设计稿、截图和测试产物，按 assets/{designs,steps,public}/<slug>/ 归类。
   - docs/designs/、docs/steps/、docs/public/ 内严禁放置非 .md 文件；文档内必须使用相对路径引用资源，禁止硬编码本机绝对路径。

2. 审批门禁（Hard Gate）：
   - 凡涉及新功能、跨模块改造、数据库 Schema 或 UI 变更，必须先在 docs/designs/ 产出 status: IN_REVIEW 的设计文档并提交用户审核。
   - 在用户明确批准（status 更新为 APPROVED）之前，严禁修改 src/ 或 desktop/ 业务代码。

3. 阶段执行与诚实验收：
   - 每一阶段开发必须在 docs/steps/ 创建或更新对应的 step 文档（IN_PROGRESS -> VERIFIED）。
   - 验证部分只写当前代码下实际运行过的命令与真实输出；禁止将单元测试、Mock 或 Fixture 验证冒充真机/跨进程端到端通过，必须单独列出“未验证边界”。

4. 公开文档同步：
   - 只有某项用户可见功能或接口真正实现并完成验证后，才能同步更新 docs/public/（及必要时的根 README.md）。禁止把未来规划或未验证能力写进 docs/public/。
```
