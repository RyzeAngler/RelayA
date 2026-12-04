import type { PlanNode } from "../../types/studioPlans";

type DependencyNode = Pick<PlanNode, "id" | "depends_on">;
type NodeSize = { width: number; height: number };
type Placement = {
  x: number;
  y: number;
  band: number;
  column: number;
  firstInColumn: boolean;
  lastInColumn: boolean;
};

const rowGap = 30;
const bandGap = 58;
const estimatedHeight = 150;

function dependencyLevels(nodes: DependencyNode[]) {
  const byId = new Map(nodes.map((node) => [node.id, node]));
  const levels = new Map<string, number>();
  const visiting = new Set<string>();
  function levelOf(id: string): number {
    const level = levels.get(id);
    if (level !== undefined) return level;
    const node = byId.get(id);
    // Ignore a missing or cyclic dependency when computing display depth.
    if (!node || visiting.has(id)) return -1;
    visiting.add(id);
    let depth = 0;
    for (const parent of node.depends_on ?? []) {
      depth = Math.max(depth, levelOf(parent) + 1);
    }
    visiting.delete(id);
    levels.set(id, depth);
    return depth;
  }
  for (const node of nodes) levelOf(node.id);
  return levels;
}

/**
 * Fold dependency levels into successive bands. Parallel steps occupy different
 * rows of the same column. Measured node heights keep disclosures from overlapping.
 */
export function layoutPlanNodes(
  nodes: DependencyNode[],
  canvasWidth: number,
  sizes: ReadonlyMap<string, NodeSize>,
) {
  const compact = canvasWidth < 570;
  const columns = compact ? 1 : 2;
  const gutter = compact ? 16 : 24;
  const columnGap = 36;
  const cardWidth = Math.min(
    274,
    Math.floor(
      (canvasWidth - gutter * 2 - columnGap * (columns - 1)) / columns,
    ),
  );
  const ranks = dependencyLevels(nodes);
  const bands: string[][][] = [];
  const independent = nodes.every((node) => !node.depends_on?.length);
  for (const [index, node] of nodes.entries()) {
    const rank = independent ? index : ranks.get(node.id)!;
    const band = (bands[Math.floor(rank / columns)] ??= []);
    (band[rank % columns] ??= []).push(node.id);
  }

  const placements = new Map<string, Placement>();
  let bandTop = 22;
  for (const [bandIndex, band] of bands.entries()) {
    let bottom = bandTop;
    for (const [column, peers] of band.entries()) {
      let y = bandTop;
      for (const [index, id] of peers.entries()) {
        placements.set(id, {
          x: gutter + column * (cardWidth + columnGap),
          y,
          band: bandIndex,
          column,
          firstInColumn: index === 0,
          lastInColumn: index === peers.length - 1,
        });
        y += (sizes.get(id)?.height ?? estimatedHeight) + rowGap;
      }
      bottom = Math.max(bottom, y - rowGap);
    }
    bandTop = bottom + bandGap;
  }
  return { placements, cardWidth, compact, height: bandTop - bandGap + 54 };
}

export type PlanLayout = ReturnType<typeof layoutPlanNodes>;

/** Route folds between bands and skip intermediate siblings via an empty side gutter. */
export function routeDependency(
  source: Placement,
  target: Placement,
  compact: boolean,
) {
  if (source.band === target.band) return { source: "right", target: "left" };
  if (
    target.band === source.band + 1 &&
    source.lastInColumn &&
    target.firstInColumn
  ) {
    return {
      source: "bottom",
      target: "top",
      bend: { centerY: target.y - bandGap / 2 },
    };
  }
  return {
    source: compact || source.column === 1 ? "left" : "right",
    target: compact || target.column === 1 ? "left" : "right",
    bend: { offset: compact ? 8 : 16 },
  };
}
