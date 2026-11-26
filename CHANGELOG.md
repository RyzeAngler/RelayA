# Changelog

All notable changes to RelayA will be documented here.

The project is still in early development. Releases should use a `vMAJOR.MINOR.PATCH`
tag and add a dated section before the tag is pushed.

## Unreleased

- Current product scope remains one-to-one task delegation between two RelayA
  desktop installations.

## 0.2.0 - 2026-11-26

- Rebuilt the Desktop workspace UI, network topology dialog, and task execution workflow.
- Added the RelayA Codex plugin, marketplace packaging, and automated task result return delivery with outbox durability.
- Refactored backend and frontend architecture against SOLID principles:
  - Enforced strict unidirectional Go package layering (`domain ← pkg ← platform ← application ← infrastructure / mcpserver ← cmd`) with `.golangci.yml` v2 `depguard` rules.
  - Segregated application ports, extracted OS file staging to `filestore`, introduced OCP provider driver and return-adapter registries, and switched REST idempotency locking to per-key locks.
  - Modularized frontend API clients, UI primitives, task/network components, and Electron main/hub/window modules.
  - Consolidated all backend, frontend, desktop, and script tests under `tests/`.
- Fixed frontend/backend API contract mismatches, team presence sorting, and missing `task.starting` event publication.

## 0.1.0

- Initial packaged Desktop workflow for macOS and Windows.
- Local RelayA Hub, MCP stdio server, LAN discovery, encrypted peer delivery,
  task acceptance, local Codex/Claude execution, and result delivery.
