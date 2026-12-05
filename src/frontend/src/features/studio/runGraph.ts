import { displayMentions } from "./composerModel";
import type { Run, Turn, TurnStatus } from "../../types/studioRuns";

export const turnLabels: Record<TurnStatus, string> = {
  pending: "等待依赖",
  queued: "已排队",
  running: "执行中",
  completed: "已完成",
  failed: "失败",
  cancelled: "已取消",
  skipped: "已跳过",
};
export function runStatus(run: Run) {
  if (
    run.turns.some((t) => ["pending", "queued", "running"].includes(t.status))
  )
    return "running";
  if (run.turns.some((t) => t.status === "failed")) return "failed";
  if (run.turns.some((t) => t.status === "cancelled")) return "cancelled";
  return "completed";
}

export const cardWidth = 172,
  cardHeight = 68,
  columnGap = 48,
  rowGap = 18;

// Kahn layers group simultaneously runnable turns and keep peers in graph order.
export function layoutRun(run: Run) {
  const parents = new Map(run.turns.map((turn) => [turn.id, 0]));
  const children = new Map(run.turns.map((turn) => [turn.id, [] as string[]]));
  for (const edge of run.edges) {
    const outgoing = children.get(edge.from_turn_id);
    if (!outgoing || !parents.has(edge.to_turn_id))
      throw new Error("依赖边引用了不存在的轮次");
    outgoing.push(edge.to_turn_id);
    parents.set(edge.to_turn_id, parents.get(edge.to_turn_id)! + 1);
  }
  let frontier = run.turns
    .map((turn) => turn.id)
    .filter((id) => parents.get(id) === 0);
  const layers: string[][] = [];
  let count = 0;
  while (frontier.length) {
    layers.push(frontier);
    count += frontier.length;
    const next: string[] = [];
    for (const id of frontier) {
      for (const child of children.get(id)!) {
        const pending = parents.get(child)! - 1;
        parents.set(child, pending);
        if (pending === 0) next.push(child);
      }
    }
    frontier = next;
  }
  if (count !== run.turns.length) throw new Error("运行依赖存在循环");
  const rows = Math.max(1, ...layers.map((layer) => layer.length));
  const positions = new Map<string, { x: number; y: number }>();
  layers.forEach((layer, col) =>
    layer.forEach((id, row) =>
      positions.set(id, {
        x: col * (cardWidth + columnGap),
        y: ((rows - layer.length) / 2 + row) * (cardHeight + rowGap),
      }),
    ),
  );
  return {
    positions,
    width: Math.max(
      cardWidth,
      layers.length * (cardWidth + columnGap) - columnGap,
    ),
    height: rows * (cardHeight + rowGap) - rowGap,
  };
}

export function turnSummary(turn: Turn, memberName?: string) {
  const title = displayMentions(turn.title, false).trim();
  const task = displayMentions(turn.task, false).trim();
  const titleNamesAgent = [memberName, turn.agent_id].some(
    (name) => name?.trim().toLowerCase() === title.toLowerCase(),
  );
  return title && !titleNamesAgent ? title : task || title;
}
