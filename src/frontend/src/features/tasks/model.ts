import type { TaskSummary } from "../../types/api";
import type { Scope, TaskFilter } from "../../state/workspace";
import { isTaskTerminal } from "../../lib/format";

export const filters: { id: TaskFilter; label: string }[] = [
  { id: "all", label: "全部" },
  { id: "pending", label: "待接受" },
  { id: "ready", label: "待执行" },
  { id: "active", label: "进行中" },
  { id: "closed", label: "已结束" },
];
export function matchesFilter(task: TaskSummary, filter: TaskFilter) {
  switch (filter) {
    case "pending":
      return task.status === "pending_acceptance" || task.status === "queued";
    case "ready":
      return task.status === "accepted";
    case "active":
      return task.status === "starting" || task.status === "running";
    case "closed":
      return isTaskTerminal(task.status);
    default:
      return true;
  }
}
export function selectTasks(
  tasks: TaskSummary[],
  personId: string,
  scope: Scope,
  search: string,
) {
  const needle = search.trim().toLocaleLowerCase();
  return tasks.filter(
    (task) =>
      (scope === "all" ||
        (scope === "sent"
          ? task.sender.person_id
          : task.recipient.person_id) === personId) &&
      (!needle ||
        [
          task.title,
          task.task_id,
          task.sender.display_name,
          task.recipient.display_name,
        ].some((value) => value.toLocaleLowerCase().includes(needle))),
  );
}
