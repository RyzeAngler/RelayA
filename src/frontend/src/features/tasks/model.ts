import type { TaskSummary } from "../../types/api";
import type { Scope, TaskFilter } from "../../state/workspace";

export const filters: { id: TaskFilter; label: string }[] = [
  { id: "all", label: "全部" },
  { id: "pending", label: "待处理" },
  { id: "active", label: "执行中" },
  { id: "completed", label: "已完成" },
];
export function matchesFilter(task: TaskSummary, filter: TaskFilter) {
  switch (filter) {
    case "pending":
      return (
        task.status === "pending_acceptance" ||
        task.status === "queued" ||
        task.status === "accepted"
      );
    case "active":
      return task.status === "starting" || task.status === "running";
    case "completed":
      return task.status === "completed";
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
