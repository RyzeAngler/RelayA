import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import {
  PlanTaskCard,
  PlanTaskView,
} from "../../../../src/frontend/src/features/studio/PlanTaskCard";
import type {
  ExecutionPlan,
  PlanNode,
} from "../../../../src/frontend/src/types/studioPlans";
import { roomAgent } from "../../fixtures/studioFixtures";

it("keeps same-adapter members and their folds distinct even alongside custom and removed members", async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  const members = [
    { ...roomAgent(), id: "author", display_name: "整理员" },
    { ...roomAgent(), id: "reviewer", display_name: "校对员" },
    { ...roomAgent("company-adapter"), display_name: "项目助手" },
  ];
  const nodes: PlanNode[] = [
    ...members.map((member) => member.id),
    "archived-member",
  ].map((id, index) => ({
    id: "task-" + index,
    agent_id: id,
    title: "核验",
    task: "检查项目入口",
    role: "verifier",

    status: "pending",
    depends_on: [],
    input_files: [],
    output_file: "",
    round: 0,
  }));
  const plan: ExecutionPlan = {
    id: "plan",
    room_id: "room-1",
    session_id: "session",
    revision: 1,
    plan_seq: 1,
    nodes,
    source_msg_id: "message",
    summary: "工作流",
    status: "draft",
    created_by_host: true,
    updated_at: "",
  };
  const container = document.createElement("div");
  const root = createRoot(container);
  try {
    await act(async () =>
      root.render(
        createElement(PlanTaskView, {
          plan,
          sessionPlans: [plan],
          agents: members,
          children: nodes.map((node) =>
            createElement(PlanTaskCard, { node, nodes, key: node.id }),
          ),
        }),
      ),
    );
    const cards = [...container.querySelectorAll("article")];
    expect(
      cards.map(
        (card) => card.querySelector(".plan-task-member strong")?.textContent,
      ),
    ).toEqual(["整理员", "校对员", "项目助手", "archived-member"]);
    expect(
      cards
        .slice(0, 2)
        .every((card) =>
          card.querySelector("svg.plan-agent-icon[data-brand='codex']"),
        ),
    ).toBe(true);
    expect(
      cards
        .slice(2)
        .every((card) =>
          card.querySelector("svg.plan-agent-icon[data-brand='generic']"),
        ),
    ).toBe(true);
    const inputs = cards.map(
      (card) =>
        card.querySelector<HTMLButtonElement>('[data-plan-port="input"]')!,
    );
    expect(
      inputs.every((input) => input.getAttribute("aria-expanded") === "false"),
    ).toBe(true);
    await act(async () => inputs[1].click());
    expect(inputs.map((input) => input.getAttribute("aria-expanded"))).toEqual([
      "false",
      "true",
      "false",
      "false",
    ]);
    expect(
      cards[1]
        .querySelector('[data-plan-port="output"]')
        ?.getAttribute("aria-expanded"),
    ).toBe("false");
  } finally {
    await act(async () => root.unmount());
  }
});
