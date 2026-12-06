import { expect, it } from "vitest";
import type {
  Run,
  Turn,
  TurnStatus,
} from "../../../../src/frontend/src/types/studioRuns";
import {
  layoutRun,
  turnSummary,
} from "../../../../src/frontend/src/features/studio/runGraph";
import {
  runStatus,
  applyTurn,
  mergeRunSnapshots,
} from "../../../../src/frontend/src/api/runSnapshots";

const turn = (id: string, status: TurnStatus): Turn => ({
  id,
  run_id: "run",
  agent_id: id,
  message_id: "msg-" + id,
  title: id,
  task: id,
  status,
});
function run(...turns: Turn[]): Run {
  return {
    id: "run",
    room_id: "room",
    session_id: "session",
    trigger_msg_id: "trigger",
    created_at: "2026-12-04T00:00:00Z",
    turns,
    edges: [],
  };
}

it("places both parallel parents before a shared dependent even when turns arrive out of order", () => {
  const graph = run(
    turn("child", "pending"),
    turn("left", "running"),
    turn("right", "running"),
  );
  graph.edges = ["left", "right"].map((id) => ({
    from_turn_id: id,
    to_turn_id: "child",
  }));
  const points = layoutRun(graph).positions;
  expect(points.get("left")!.x).toBe(points.get("right")!.x);
  expect(points.get("left")!.y).not.toBe(points.get("right")!.y);
  expect(points.get("child")!.x).toBeGreaterThan(points.get("left")!.x);
});
it("preserves terminal SSE updates across stale REST reads and leaves an independent branch active", () => {
  const initial = run(
    turn("a", "pending"),
    turn("b", "running"),
    turn("c", "pending"),
  );
  initial.edges = [{ from_turn_id: "a", to_turn_id: "c" }];
  const failed = applyTurn({ runs: [initial] }, turn("a", "failed"));
  const skipped = applyTurn(failed, {
    ...turn("c", "skipped"),
    blocked_by: "a",
  });
  const snapshot = mergeRunSnapshots(skipped, { runs: [initial] });
  expect(snapshot.runs[0].turns).toEqual([
    turn("a", "failed"),
    turn("b", "running"),
    { ...turn("c", "skipped"), blocked_by: "a" },
  ]);
  expect(snapshot.runs[0].edges).toEqual(initial.edges);
  expect(runStatus(snapshot.runs[0])).toBe("running");
  expect(runStatus(applyTurn(snapshot, turn("b", "completed")).runs[0])).toBe(
    "failed",
  );
  expect(runStatus(run(turn("a", "cancelled"), turn("b", "skipped")))).toBe(
    "cancelled",
  );
  expect(runStatus(run(turn("a", "completed")))).toBe("completed");
});

it("shows readable task text when a turn title repeats its member and honors a distinct title", () => {
  const node = {
    ...turn("writer", "running"),
    title: "Codex",
    task: "交给 @{a-1:QA-Review} 检查订单",
  };
  expect(turnSummary(node, "Codex")).toBe("交给 @QA-Review 检查订单");
  expect(
    turnSummary({ ...node, title: "核验 @{a-1:QA-Review} 的订单" }, "Codex"),
  ).toBe("核验 @QA-Review 的订单");
});
