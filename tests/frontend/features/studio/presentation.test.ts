import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { describe, expect, it } from "vitest";
import { MessageCard } from "../../../../src/frontend/src/features/studio/MessageCard";
import { AgentContext } from "../../../../src/frontend/src/features/studio/AgentContext";
import { UsageMetrics } from "../../../../src/frontend/src/features/monitor/UsageMetrics";
import { localizeProtectionReason } from "../../../../src/frontend/src/features/agents/ExternalProcessesPanel";
import {
  roomAgent,
  roomMessage,
  usageSummary,
} from "../../fixtures/studioFixtures";
function markup(
  component: Parameters<typeof renderToStaticMarkup>[0],
): HTMLElement {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  const container = document.createElement("div");
  container.innerHTML = renderToStaticMarkup(
    createElement(QueryClientProvider, { client }, component),
  );
  client.clear();
  return container;
}
describe("Studio presentation invariants", () => {
  it("renders chat content and actionable file conflicts while keeping execution events in the run window", () => {
    const node = markup(
      createElement(MessageCard, {
        message: roomMessage(),
        agents: [roomAgent(), roomAgent("antigravity")],
      }),
    );
    expect(node.querySelector(".trace-box")).toBeNull();
    expect(
      node.querySelector(".msg-body .message-content")?.textContent,
    ).toContain("已完成调整");
    expect(node.querySelector('[role="alert"]')?.textContent).toContain(
      "src/change.go",
    );
    expect(node.textContent).not.toMatch(
      /回复操作|记入项目共识|@Antigravity 复核/,
    );
  });
  it("never invents context percentages, quota gauges or request timings for unknown sources", () => {
    const summary = usageSummary();
    const node = markup(
      createElement("div", null, createElement(UsageMetrics, { summary })),
    );
    expect(node.querySelectorAll(".monitor-kpi")).toHaveLength(3);
    expect(
      Array.from(
        node.querySelectorAll(".mon-metric-value"),
        (metric) => metric.textContent,
      ).slice(1),
    ).toEqual(["—", "—"]);
    expect(node.textContent).not.toMatch(/上下文占用|费用估算|缓存命中率/);
    expect(node.textContent).not.toMatch(/启动服务|重启进程|关闭进程/);
  });
  it("copies an actual Codex resume command and keeps DeepSeek on its real native session boundary", () => {
    for (const type of ["codex", "deepseek-harness"] as const) {
      const agent = roomAgent(type);
      const node = markup(
        createElement(AgentContext, {
          roomID: "room-1",
          agents: [agent],
          selectedID: agent.id,
          onSelect: () => {},
        }),
      );
      expect(node.textContent).toContain(agent.provider_session_id);
      expect(node.textContent).toContain("复制 Session ID");
      expect(node.textContent?.includes("复制恢复命令")).toBe(type === "codex");
    }
  });
  it("keeps text deltas out of chat and labels replies from removed agents", () => {
    const base = roomMessage();
    const node = markup(
      createElement(MessageCard, {
        message: {
          ...base,
          sender_agent_id: "removed-agent",
          trace_steps: [
            ...base.trace_steps,
            { type: "text_delta", text: "chunk" },
          ],
        },
        agents: [roomAgent()],
      }),
    );
    expect(node.querySelector(".trace-step")).toBeNull();
    expect(node.textContent).not.toContain("chunk");
    expect(node.textContent).toContain("已移出智能体");
    expect(node.textContent).not.toContain("系统的消息");
  });
  it("keeps the usage panel focused on three metrics and localizes process protection reasons", () => {
    const summary = { ...usageSummary(), cache_write_tokens: 1500 };
    const node = markup(createElement(UsageMetrics, { summary }));
    expect(node.textContent).not.toContain("缓存写入");
    expect(localizeProtectionReason("interactive terminal process")).toContain(
      "交互式终端进程受保护",
    );
  });
  it("omits redundant avatar badge on user messages", () => {
    const node = markup(
      createElement(MessageCard, {
        message: {
          ...roomMessage(),
          id: "msg-user",
          sender_kind: "user",
          sender_agent_id: "",
          content_markdown: "@Codex 检查样式",
        },
        agents: [roomAgent()],
      }),
    );
    expect(node.querySelector(".agent-letter")).toBeNull();
    expect(node.querySelector(".msg-head > span")?.textContent).toBe("我");
    expect(node.querySelector(".message-content")?.textContent).toBe(
      "@Codex 检查样式",
    );
  });
});
