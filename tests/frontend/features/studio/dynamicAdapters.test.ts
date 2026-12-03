import { act, createElement } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";
import { AgentConfigGrid } from "../../../../src/frontend/src/features/agents/AgentConfigGrid";
import {
  adapterToneClass,
  formatAgentFallback,
  supportsHubTask,
  supportsNativeTUI,
  supportsStudio,
  type AgentCatalogEntry,
} from "../../../../src/frontend/src/types/studio";

let root: Root | undefined;
afterEach(async () => {
  if (root) await act(async () => root?.unmount());
  root = undefined;
  document.body.replaceChildren();
});

function render(element: Parameters<Root["render"]>[0]) {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  const container = document.createElement("div");
  document.body.append(container);
  root = createRoot(container);
  return act(async () => root!.render(element));
}

describe("dynamic adapter plugin presentation", () => {
  it("evaluates adapter capabilities dynamically without hardcoded provider enums", () => {
    const plugin: AgentCatalogEntry = {
      agent_type: "gemini-cli",
      display_name: "Gemini CLI",
      source: "user",
      plugin_version: "1.2.0",
      plugin_path: "/work/adapters/gemini-cli",
      protocol: "suxuan.adapter.v1",
      capabilities: {
        studio_chat: true,
        native_tui: false,
        hub_task: false,
        project_register: false,
        list_models: true,
      },
      available: true,
      native_tui: false,
      hub_available: false,
      executable: "/usr/local/bin/gemini",
      version: "0.9.1",
      install_hint: "",
      native_storage_hint: "~/.gemini/",
      visibility_boundary: "复用原生 CLI 登录，不托管账号或模型。",
      desktop_app_available: false,
      diagnostic: "",
    };
    expect(supportsStudio(plugin)).toBe(true);
    expect(supportsNativeTUI(plugin)).toBe(false);
    expect(supportsHubTask(plugin)).toBe(false);
    expect(adapterToneClass(plugin.agent_type)).toBe("external");
    expect(formatAgentFallback("gemini-cli")).toBe("Gemini Cli");
  });

  it("renders built-in and external plugin adapters with source badges, capabilities and scan dirs", async () => {
    const entries: AgentCatalogEntry[] = [
      {
        agent_type: "codex",
        display_name: "Codex",
        source: "builtin",
        plugin_version: "builtin",
        protocol: "builtin",
        capabilities: {
          studio_chat: true,
          native_tui: true,
          hub_task: true,
          project_register: true,
          list_models: true,
        },
        available: true,
        native_tui: true,
        hub_available: true,
        executable: "/fixture/bin/codex",
        version: "0.154.0",
        install_hint: "",
        native_storage_hint: "~/.codex/sessions/",
        visibility_boundary: "复用原生目录。",
        desktop_app_available: false,
        diagnostic: "",
      },
      {
        agent_type: "gemini-cli",
        display_name: "Gemini CLI",
        source: "user",
        plugin_version: "1.0.0",
        protocol: "suxuan.adapter.v1",
        capabilities: {
          studio_chat: true,
          native_tui: false,
          hub_task: false,
          project_register: false,
          list_models: false,
        },
        available: true,
        executable: "/fixture/bin/gemini",
        version: "0.9.0",
        install_hint: "",
        native_storage_hint: "~/.gemini/",
        visibility_boundary: "外置纯通道插件。",
        desktop_app_available: false,
        diagnostic: "",
      },
    ];
    await render(
      createElement(AgentConfigGrid, {
        agents: entries,
        adapterDirs: ["/work/Suxuan/adapters"],
      }),
    );
    const cards = document.querySelectorAll(".studio-agent-config");
    expect(cards.length).toBe(2);
    expect(document.body.textContent).toContain("外置插件 v1.0.0");
    expect(document.body.textContent).toContain("suxuan.adapter.v1");
    expect(document.body.textContent).toContain("原生终端");
    expect(document.body.textContent).toContain("/work/Suxuan/adapters");
  });
});
