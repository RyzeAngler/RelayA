import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { describe, expect, it } from "vitest";
import { MessageCard } from "../../../../src/frontend/src/features/studio/MessageCard";
import { AgentContext } from "../../../../src/frontend/src/features/studio/AgentContext";
import { QuotaPools } from "../../../../src/frontend/src/features/monitor/QuotaPools";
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
  it("shows every execution record collapsed by default and exposes concrete file conflicts", () => {
    const node = markup(
      createElement(MessageCard, {
        message: roomMessage(),
        agents: [roomAgent(), roomAgent("antigravity")],
        onDiff: () => {},
      }),
    );
    expect(node.querySelector(".trace-box")?.hasAttribute("open")).toBe(false);
    expect(node.querySelectorAll(".trace-step")).toHaveLength(2);
    expect(node.querySelector(".trace-details")?.textContent).toContain(
      "input_tokens",
    );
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
      createElement(
        "div",
        null,
        createElement(UsageMetrics, { summary }),
        createElement(QuotaPools, { summary }),
      ),
    );
    expect(node.textContent).toContain("上下文占用未知");
    expect(node.textContent).toContain("订阅配额未知");
    expect(node.querySelectorAll("progress")).toHaveLength(0);
    expect(node.querySelectorAll(".context-breakdown > div")).toHaveLength(10);
    expect(
      node.querySelectorAll(".context-breakdown strong")[0].textContent,
    ).toBe("未知");
    expect(node.textContent).toContain("20.0%");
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
  it("hides internal context_synced/text_delta trace noise and labels removed agents honestly", () => {
    const base = roomMessage();
    const node = markup(
      createElement(MessageCard, {
        message: {
          ...base,
          sender_agent_id: "removed-agent",
          trace_steps: [
            ...base.trace_steps,
            { type: "text_delta", text: "chunk" },
            {
              type: "context_synced",
              raw_json: { consensus_digest: "abc", covered_through_seq: 1 },
            },
          ],
        },
        agents: [roomAgent()],
        onDiff: () => {},
      }),
    );
    expect(node.querySelectorAll(".trace-step")).toHaveLength(2);
    expect(node.textContent).not.toContain("context_synced");
    expect(node.textContent).toContain("已移出智能体");
    expect(node.textContent).not.toContain("系统的消息");
  });
  it("shows cache write tokens when present and localizes external process protection reasons", () => {
    const summary = { ...usageSummary(), cache_write_tokens: 1500 };
    const node = markup(createElement(UsageMetrics, { summary }));
    expect(node.textContent).toContain("缓存写入");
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
        onDiff: () => {},
      }),
    );
    expect(node.querySelector(".agent-letter")).toBeNull();
    expect(node.querySelector(".message-identity")?.textContent).toBe("我");
    expect(node.querySelector(".message-content")?.textContent).toBe(
      "@Codex 检查样式",
    );
  });
});
