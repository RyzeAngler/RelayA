import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { AntigravityTurn } from "../../../../src/frontend/src/features/studio/terminal/AntigravityTurn";
import type {
  RoomMessage,
  StreamTrace,
} from "../../../../src/frontend/src/types/studio";
import { roomMessage } from "../../fixtures/studioFixtures";

function command(
  index: number,
  state: "ACTIVE" | "DONE",
  info: { parameters?: string; output?: string },
): StreamTrace {
  return {
    type: "tool_step",
    name: "run_command",
    capability_kind: "tool",
    raw_json: {
      event: "step_update",
      step_update: {
        step_index: index,
        state,
        step_type: "tool_call",
        tool_info: { name: "run_command", ...info },
      },
    },
  };
}

function render(
  steps: StreamTrace[],
  status: RoomMessage["status"] = "streaming",
  body = "",
) {
  const node = document.createElement("div");
  node.innerHTML = renderToStaticMarkup(
    createElement(AntigravityTurn, {
      message: {
        ...roomMessage(),
        sender_agent_id: "agent-antigravity",
        status,
        trace_steps: steps,
        content_markdown: body,
      },
    }),
  );
  return node;
}

describe("Antigravity turn transcript", () => {
  it("shows an ACTIVE command before output, then merges DONE by step index without merging another run_command", () => {
    const started = command(3, "ACTIVE", {
      parameters: JSON.stringify({
        CommandLine: "git status --short",
        Cwd: "/work/demo",
      }),
    });
    const live = render([started]);
    expect(live.querySelector(".agy-tool-label")?.textContent).toBe(
      "执行命令 · 运行中",
    );
    expect(live.querySelector(".agy-tool-input")?.textContent).toBe(
      "git status --short",
    );
    expect(live.querySelector(".agy-tool-output")).toBeNull();

    const nativeOutput = [
      "Created At: 2026-12-02T12:00:00Z",
      "Completed At: 2026-12-02T12:00:01Z",
      "Command exited with code 2.",
      "",
      "Command output:",
      "first line",
      "  second line",
    ].join("\n");
    const concurrent = command(4, "ACTIVE", {
      parameters: JSON.stringify({ CommandLine: "git status --short" }),
    });
    const view = render([
      started,
      concurrent,
      command(3, "DONE", { output: nativeOutput }),
    ]);
    const tools = [...view.querySelectorAll(".agy-tool")];
    expect(tools).toHaveLength(2);
    expect(tools[0].querySelector(".agy-tool-label")?.textContent).toBe(
      "执行命令 · 退出码 2",
    );
    expect(tools[0].querySelector(".agy-tool-input")?.textContent).toBe(
      "git status --short",
    );
    expect(tools[0].querySelector(".agy-tool-output")?.textContent).toBe(
      "first line\n  second line",
    );
    expect(tools[1].querySelector(".agy-tool-label")?.textContent).toBe(
      "执行命令 · 运行中",
    );
    expect(tools[1].querySelector(".agy-tool-input")?.textContent).toBe(
      "git status --short",
    );
    expect(tools[1].querySelector(".agy-tool-output")).toBeNull();
  });

  it("keeps unrecognized native output verbatim and never invents an exit code", () => {
    const output = "native failure: session closed\n  partial stdout\n";
    const view = render(
      [command(0, "DONE", { parameters: '{"CommandLine":"pwd"}', output })],
      "failed",
    );
    expect(view.querySelector(".agy-tool-output")?.textContent).toBe(output);
    expect(view.querySelector(".agy-tool-label")?.textContent).toBe("执行命令");
  });

  it("renders Markdown across interleaved usage, preserves tool order, and displays the completed reply once", () => {
    const first = "修改 **两个文件**。";
    const second = "查看 `README.md`。";
    const steps: StreamTrace[] = [
      { type: "text_delta", text: "修改 **两个" },
      {
        type: "raw_usage",
        usage_kind: "step_reported",
        raw_json: {
          event: "step_update",
          step_update: { usage: { input_tokens: 41 } },
        },
      },
      { type: "text_delta", text: "文件**。" },
      command(6, "DONE", {
        parameters: '{"CommandLine":"pwd"}',
        output: "/work/demo",
      }),
      { type: "text_delta", text: second },
    ];
    const view = render(steps, "completed", first + second);
    expect([...view.children].map((part) => part.className)).toEqual([
      "message-content",
      "agy-tool",
      "message-content",
    ]);
    expect(view.firstElementChild?.textContent).toBe("修改 两个文件。");
    expect(view.firstElementChild?.querySelector("strong")?.textContent).toBe(
      "两个文件",
    );
    expect(view.lastElementChild?.textContent).toBe("查看 README.md。");
    expect(view.lastElementChild?.querySelector("code")?.textContent).toBe(
      "README.md",
    );
    expect(view.textContent).not.toContain("input_tokens");
    expect(
      render([], "completed", second).querySelector("code")?.textContent,
    ).toBe("README.md");
  });
});
