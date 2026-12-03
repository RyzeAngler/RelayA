import { expect, it } from "vitest";
import {
  layoutPlanNodes,
  routeDependency,
} from "../../../../src/frontend/src/features/studio/planGraphLayout";

const task = (id: string, ...depends_on: string[]) => ({ id, depends_on });

it("keeps both branches before a wrapped join even with an expanded peer", () => {
  const nodes = [
    task("join", "left", "right"),
    task("left", "start"),
    task("right", "start"),
    task("start"),
  ];
  const expandedHeight = 320;
  const { placements } = layoutPlanNodes(
    nodes,
    700,
    new Map([["left", { width: 302, height: expandedHeight }]]),
  );
  const left = placements.get("left")!;
  const right = placements.get("right")!;
  const join = placements.get("join")!;
  expect(left.x).toBe(right.x);
  expect(left.y + expandedHeight).toBeLessThan(right.y);
  expect(right.y).toBeLessThan(join.y);
  expect(placements.get("start")!.x).toBe(join.x);
  expect(routeDependency(left, join, false)).toMatchObject({
    source: "left",
    target: "right",
  });
  expect(routeDependency(right, join, false)).toMatchObject({
    source: "bottom",
    target: "top",
  });
});

it("preserves earlier placements as two pairs of rework nodes are appended", () => {
  const nodes = [task("draft"), task("review", "draft")];
  const before = layoutPlanNodes(nodes, 700, new Map());
  const after = layoutPlanNodes(
    [
      ...nodes,
      task("fix", "review"),
      task("check", "fix"),
      task("fix2", "check"),
      task("check2", "fix2"),
    ],
    700,
    new Map(),
  );
  for (const node of nodes)
    expect(after.placements.get(node.id)).toEqual(
      before.placements.get(node.id),
    );
  expect(after.placements.get("fix")!.y).toBeGreaterThan(
    after.placements.get("review")!.y,
  );
  expect(after.placements.get("fix2")!.band).toBe(2);
});

it("uses full-width cards and side-routes long links on narrow canvases", () => {
  const nodes = [
    task("start"),
    task("amend", "start"),
    task("final", "start", "amend"),
  ];
  const layout = layoutPlanNodes(nodes, 390, new Map());
  const [start, amend, final] = nodes.map(
    (node) => layout.placements.get(node.id)!,
  );
  expect(start.x).toBe(final.x);
  expect(layout.cardWidth).toBeGreaterThan(340);
  expect(start.y).toBeLessThan(amend.y);
  expect(amend.y).toBeLessThan(final.y);
  expect(routeDependency(start, final, layout.compact)).toMatchObject({
    source: "left",
    target: "left",
  });
});

it("places independent tasks side by side on a wide canvas", () => {
  const { placements } = layoutPlanNodes(
    [task("a"), task("b")],
    700,
    new Map(),
  );
  expect(placements.get("a")!.y).toBe(placements.get("b")!.y);
  expect(placements.get("a")!.x).toBeLessThan(placements.get("b")!.x);
});
