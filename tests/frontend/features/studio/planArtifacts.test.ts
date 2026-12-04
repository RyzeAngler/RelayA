import { describe, expect, it } from "vitest";
import {
  artifactAvailability,
  splitArtifactDocument,
  indexPlanArtifacts,
  planArtifactQuery,
} from "../../../../src/frontend/src/features/studio/planArtifacts";
import type {
  ExecutionPlan,
  PlanNode,
} from "../../../../src/frontend/src/types/studioPlans";

const delivered: PlanNode = {
  id: "verify",
  title: "核验",
  role: "verifier",

  agent_id: "checker",
  task: "对照源码核验",
  depends_on: [],
  input_files: [],
  output_file: "docs/.suxuan/s/report.md",
  round: 0,
  status: "blocked",
  message_id: "reply-1",
  verdict: "needs_fix",
};
const previous: ExecutionPlan = {
  id: "one",
  revision: 3,
  room_id: "room",
  session_id: "s",
  plan_seq: 1,
  source_msg_id: "m",
  created_by_host: true,
  summary: "核验",
  status: "paused",
  nodes: [delivered],
  updated_at: "",
};
const current: ExecutionPlan = {
  ...previous,
  id: "two",
  plan_seq: 2,
  nodes: [],
};

describe("plan artifact ownership", () => {
  it("resolves a prior receipt only within the current room, session and history", () => {
    const unrelated = [
      { ...previous, room_id: "other" },
      { ...previous, session_id: "other" },
      { ...previous, plan_seq: 3 },
      { ...previous, nodes: [{ ...delivered, message_id: "" }] },
    ];
    expect(indexPlanArtifacts(current, unrelated).size).toBe(0);
    const owner = indexPlanArtifacts(current, [previous, ...unrelated]).get(
      delivered.output_file,
    );
    expect(owner?.plan.id).toBe(previous.id);
    expect(owner?.node.id).toBe(delivered.id);
  });
  it("preserves a same-plan pending producer even when an older receipt has the same path", () => {
    const pending: PlanNode = {
      ...delivered,
      id: "rewrite",
      status: "running",
      output_file: delivered.output_file.toUpperCase(),
      message_id: undefined,
      verdict: undefined,
    };
    const owner = indexPlanArtifacts({ ...current, nodes: [pending] }, [
      previous,
    ]).get(delivered.output_file);
    expect(owner?.node.id).toBe("rewrite");
    expect(artifactAvailability(current, pending)).toBe("waiting");
    expect(
      artifactAvailability({ ...current, status: "canceled" }, pending),
    ).toBe("unavailable");
    expect(
      artifactAvailability(current, { ...pending, status: "completed" }),
    ).toBe("unavailable");
    expect(artifactAvailability(current, delivered)).toBe("delivered");
  });
  it("separates a retry's new file and receipt in the preview cache", () => {
    const original = planArtifactQuery({
      plan: previous,
      node: delivered,
    }).queryKey;
    for (const changes of [
      { output_file: "docs/.suxuan/s/retry.md" },
      { message_id: "reply-2" },
    ]) {
      expect(
        planArtifactQuery({
          plan: previous,
          node: { ...delivered, ...changes },
        }).queryKey,
      ).not.toEqual(original);
    }
  });
  it("separates the receipt metadata from the readable Markdown body", () => {
    expect(
      splitArtifactDocument(
        "---\r\nverdict: pass\r\n---\r\n\r\n## 核验结果\n\n通过",
      ),
    ).toEqual({
      metadata: "---\r\nverdict: pass\r\n---",
      body: "## 核验结果\n\n通过",
    });
    expect(splitArtifactDocument("核验\n---\n原文")).toEqual({
      metadata: "",
      body: "核验\n---\n原文",
    });
  });
});

it("resolves each file in a multi-file handoff and separates its verified revision in the preview cache", () => {
  const deliveries = ["方案.md", "契约.json"].map((name, i) => ({
    path: "docs/.suxuan/session/codex/" + name,
    sha256: String(i),
    bytes: 10,
  }));
  const producer = {
    ...previous,
    nodes: [{ ...delivered, output_file: deliveries[0].path, deliveries }],
  };
  const index = indexPlanArtifacts(current, [producer]);
  const first = index.get(deliveries[0].path)!;
  const second = index.get(deliveries[1].path)!;
  expect(first.path).toBe(deliveries[0].path);
  expect(second.path).toBe(deliveries[1].path);
  expect(planArtifactQuery(first).queryKey).not.toEqual(
    planArtifactQuery(second).queryKey,
  );
  expect(
    planArtifactQuery({ ...second, sha256: "changed" }).queryKey,
  ).not.toEqual(planArtifactQuery(second).queryKey);
});
