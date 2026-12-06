# RelayA Repository Guidelines for Coding Agents

Any UI/UX or Electron window change MUST strictly follow DESIGN.md.

This file defines mandatory workspace rules for all AI coding agents (Codex, Antigravity, DeepSeek Harness, Claude Code, etc.) working in RelayA.

## 1. Documentation Governance (Mandatory)

Read [docs/README.md](docs/README.md) before creating or editing any documentation, architecture plan, or feature implementation.

- **Directory separation**:
  - `docs/designs/` — Design & architecture proposals for user review (template: [docs/templates/design.md](docs/templates/design.md)).
  - `docs/steps/` — Phase execution logs and QA verification records (template: [docs/templates/step.md](docs/templates/step.md)).
  - `docs/public/` — Public user/developer/API documentation (template: [docs/templates/public.md](docs/templates/public.md)).
  - `docs/assets/` — All images, design mockups, screenshots, and QA JSON artifacts under `assets/{designs,steps,public}/`.
- **Markdown-only rule**: Never place images, binaries, or JSON artifacts inside `docs/designs/`, `docs/steps/`, or `docs/public/`. Always use repository-relative links (never hardcode machine-specific absolute workspace paths).
- **Approval gate before coding**: Any new feature, architectural change, database schema change, or UI redesign MUST first have an `APPROVED` design document in `docs/designs/` before editing `src/` or `desktop/` source code. While a design is `DRAFT` or `IN_REVIEW`, stop after writing the doc and wait for user approval.
- **Honest verification & clean public docs**:
  - In `docs/steps/`, record only commands actually run after the final edit and clearly separate unit/fixture checks from real CLI, multi-process, or installer verification.
  - Never document unimplemented plans, draft states, or unverified features inside `docs/public/`.

## 2. Engineering Boundaries

- Backend follows domain (`src/backend/domain`), application (`src/backend/application`), infrastructure (`src/backend/infrastructure`), and platform (`src/backend/platform`) boundaries. UI (`src/frontend`) and MCP (`src/backend/mcpserver`) never access SQLite directly.
- Do not introduce silent fallbacks, fake completion states, or swallowed repository/network/provider errors.
- Preserve existing unrelated comments and docstrings; follow local formatting, vet, race tests, and frontend build/test checks before claiming completion.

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
