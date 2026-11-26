import { describe, expect, it } from "vitest";
import { fixtures } from "../../fixtures/fixtures";
import {
  matchesFilter,
  selectTasks,
} from "../../../../src/frontend/src/features/tasks/model";
import type { TaskStatus } from "../../../../src/frontend/src/types/api";
import type { TaskFilter } from "../../../../src/frontend/src/state/workspace";

describe("task workbench selection", () => {
  it("searches within the selected mailbox without leaking sent tasks into inbox", () => {
    const { tasks, node } = fixtures();
    expect(
      selectTasks(tasks, node.person.person_id, "inbox", "林远").map(
        (task) => task.task_id,
      ),
    ).toEqual(["RA-042"]);
    expect(
      selectTasks(tasks, node.person.person_id, "sent", "林远").map(
        (task) => task.task_id,
      ),
    ).toEqual(["RA-043"]);
    expect(
      selectTasks(tasks, node.person.person_id, "all", "  ra-044 ").map(
        (task) => task.task_id,
      ),
    ).toEqual(["RA-044"]);
  });
  it("returns an empty result for empty data and unmatched searches", () => {
    const { tasks } = fixtures();
    expect(selectTasks([], "p_wang", "all", "")).toEqual([]);
    expect(selectTasks(tasks, "p_wang", "all", "unrelated")).toEqual([]);
  });
  it.each<[TaskFilter, TaskStatus[]]>([
    ["pending", ["queued", "pending_acceptance"]],
    ["ready", ["accepted"]],
    ["active", ["starting", "running"]],
    ["closed", ["completed", "failed", "cancelled", "rejected"]],
  ])(
    "partitions %s without conflating acceptance, execution and terminal states",
    (filter, expected) => {
      const statuses: TaskStatus[] = [
        "queued",
        "pending_acceptance",
        "accepted",
        "starting",
        "running",
        "completed",
        "failed",
        "cancelled",
        "rejected",
      ];
      const task = fixtures().tasks[0];
      expect(
        statuses.filter((status) => matchesFilter({ ...task, status }, filter)),
      ).toEqual(expected);
      expect(
        statuses.every((status) => matchesFilter({ ...task, status }, "all")),
      ).toBe(true);
    },
  );
});
