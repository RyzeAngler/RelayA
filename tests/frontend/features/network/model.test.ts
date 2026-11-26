import { describe, expect, it } from "vitest";
import { fixtures } from "../../fixtures/fixtures";
import { buildNetwork } from "../../../../src/frontend/src/features/network/model";

describe("collaboration network", () => {
  it("shares one person node across tasks and preserves directed roles", () => {
    const { tasks } = fixtures();
    const graph = buildNetwork(tasks, { kind: "task", id: "RA-042" });
    expect(
      graph.nodes.filter((node) => node.id === "person:p_lin"),
    ).toHaveLength(1);
    expect(graph.nodes.some((node) => node.id === "task:RA-043")).toBe(true);
    expect(graph.edges).toEqual(
      expect.arrayContaining([
        expect.objectContaining({
          source: "person:p_lin",
          target: "task:RA-042",
          label: "发起",
        }),
        expect.objectContaining({
          source: "task:RA-042",
          target: "person:p_wang",
          label: "执行",
        }),
      ]),
    );
    expect(
      graph.edges.every(
        (edge) =>
          graph.nodes.some((node) => node.id === edge.source) &&
          graph.nodes.some((node) => node.id === edge.target),
      ),
    ).toBe(true);
  });
  it("limits direct task scope without inventing unrelated participants", () => {
    const graph = buildNetwork(
      fixtures().tasks,
      { kind: "task", id: "RA-042" },
      12,
      1,
    );
    expect(graph.nodes.map((node) => node.id).sort()).toEqual([
      "person:p_lin",
      "person:p_wang",
      "task:RA-042",
    ]);
    expect(graph.shown).toBe(1);
  });
  it("keeps the centered task when a small limit would otherwise omit it", () => {
    const graph = buildNetwork(
      fixtures().tasks,
      { kind: "task", id: "RA-045" },
      1,
    );
    expect(graph.nodes.find((node) => node.data.central)?.id).toBe(
      "task:RA-045",
    );
    expect(graph.shown).toBe(1);
    expect(graph.total).toBe(4);
  });
  it("expands person networks through their shared tasks", () => {
    const { tasks, node } = fixtures();
    const direct = buildNetwork(tasks, { kind: "person", id: "p_lin" }, 12, 1);
    const expanded = buildNetwork(
      tasks,
      { kind: "person", id: "p_lin" },
      12,
      2,
    );
    expect(direct.nodes.map((item) => item.id).sort()).toEqual([
      "person:p_lin",
      "task:RA-042",
      "task:RA-043",
    ]);
    expect(
      expanded.nodes.some(
        (item) => item.id === `person:${node.person.person_id}`,
      ),
    ).toBe(true);
    expect(expanded.nodes.some((item) => item.id === "task:RA-045")).toBe(
      false,
    );
  });
  it("deduplicates self delegation without dropping either role", () => {
    const task = fixtures().tasks[0];
    const graph = buildNetwork([{ ...task, sender: task.recipient }], {
      kind: "task",
      id: task.task_id,
    });
    expect(graph.nodes).toHaveLength(2);
    expect(graph.edges).toHaveLength(2);
    expect(new Set(graph.edges.map((edge) => edge.id)).size).toBe(2);
  });
  it("represents an empty personal network honestly", () => {
    const { node } = fixtures();
    const graph = buildNetwork(
      [],
      { kind: "person", id: node.person.person_id },
      12,
      2,
      node.person,
    );
    expect(graph.nodes).toHaveLength(1);
    expect(graph.nodes[0].data.title).toBe("王宁");
    expect(graph.edges).toEqual([]);
    expect(graph.total).toBe(0);
  });
});
