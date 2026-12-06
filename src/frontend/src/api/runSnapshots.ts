import { replaceEqualDeep } from "@tanstack/react-query";
import type { Run, Turn, TurnStatus } from "../types/studioRuns";

export function runStatus(run: Run) {
  if (
    run.turns.some((t) => ["pending", "queued", "running"].includes(t.status))
  )
    return "running";
  if (run.turns.some((t) => t.status === "failed")) return "failed";
  if (run.turns.some((t) => t.status === "cancelled")) return "cancelled";
  return "completed";
}

export type RoomRuns = { runs: Run[] };
const stage: Record<TurnStatus, number> = {
  pending: 0,
  queued: 1,
  running: 2,
  completed: 3,
  failed: 3,
  cancelled: 3,
  skipped: 3,
};

function latestTurn(prior: Turn, next: Turn): Turn {
  return stage[prior.status] > stage[next.status] ? prior : next;
}

// The topology is immutable. A delayed GET or run.created can never rewind a turn.
export function mergeRunSnapshots(
  previous: RoomRuns | undefined,
  incoming: RoomRuns,
): RoomRuns {
  const runs = new Map((previous?.runs ?? []).map((run) => [run.id, run]));
  for (const run of incoming.runs ?? []) {
    const prior = runs.get(run.id);
    const turns = new Map(prior?.turns.map((turn) => [turn.id, turn]));
    runs.set(run.id, {
      ...run,
      edges: run.edges ?? [],
      turns: (run.turns ?? []).map((turn) =>
        latestTurn(turns.get(turn.id) ?? turn, turn),
      ),
    });
  }
  return replaceEqualDeep(previous, {
    runs: [...runs.values()].sort(
      (a, b) =>
        b.created_at.localeCompare(a.created_at) || a.id.localeCompare(b.id),
    ),
  });
}

export function applyTurn(snapshot: RoomRuns, update: Turn): RoomRuns {
  return {
    runs: snapshot.runs.map((run) =>
      run.id !== update.run_id
        ? run
        : {
            ...run,
            turns: run.turns.map((turn) =>
              turn.id === update.id ? latestTurn(turn, update) : turn,
            ),
          },
    ),
  };
}
