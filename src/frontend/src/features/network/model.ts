import type { Edge, Node } from "@xyflow/react";
import type { PersonRef, TaskSummary } from "../../types/api";
import type { NetworkCenter } from "../../state/workspace";

export type NetworkNodeData = {
  kind: "person" | "task";
  title: string;
  central: boolean;
  emphasized?: boolean;
  subtitle?: string;
  deviceLabel?: string;
  local?: boolean;
  person?: PersonRef;
  task?: TaskSummary;
};
export type NetworkNode = Node<NetworkNodeData, "relationship">;
export function centerKey(center: NetworkCenter) {
  return `${center.kind}:${center.id}`;
}

export function buildNetwork(
  tasks: TaskSummary[],
  center: NetworkCenter,
  limit = 12,
  depth = 2,
  identity?: PersonRef,
) {
  const rootTask = tasks.find((task) => task.task_id === center.id);
  const relatedPeople = new Set(
    center.kind === "person"
      ? [center.id]
      : rootTask
        ? [rootTask.sender.person_id, rootTask.recipient.person_id]
        : [],
  );
  const related = tasks.filter((task) =>
    center.kind === "task" && depth === 1
      ? task.task_id === center.id
      : relatedPeople.has(task.sender.person_id) ||
        relatedPeople.has(task.recipient.person_id),
  );
  const chosen =
    center.kind === "task" && rootTask
      ? [
          rootTask,
          ...related.filter((task) => task.task_id !== rootTask.task_id),
        ].slice(0, limit)
      : related.slice(0, limit);
  const centerId = centerKey(center);
  const data = new Map<string, NetworkNodeData>();
  const edges: Edge[] = [];
  function addPerson(person: PersonRef) {
    const id = `person:${person.person_id}`;
    data.set(id, {
      kind: "person",
      title: person.display_name || "未命名成员",
      person,
      central: id === centerId,
    });
  }
  if (identity && center.kind === "person") addPerson(identity);
  for (const task of chosen) {
    const id = `task:${task.task_id}`;
    data.set(id, {
      kind: "task",
      title: task.title || "未命名任务",
      task,
      central: id === centerId,
    });
    for (const [person, role] of [
      [task.sender, "sender"],
      [task.recipient, "recipient"],
    ] as const) {
      if (center.kind === "task" && !relatedPeople.has(person.person_id))
        continue;
      if (
        center.kind === "person" &&
        depth === 1 &&
        person.person_id !== center.id
      )
        continue;
      addPerson(person);
      edges.push({
        id: `${task.task_id}:${role}`,
        source: role === "sender" ? `person:${person.person_id}` : id,
        target: role === "sender" ? id : `person:${person.person_id}`,
        label: role === "sender" ? "发起" : "执行",
        type: "relationship",
      });
    }
  }
  if (!data.has(centerId))
    data.set(centerId, {
      kind: center.kind,
      title: identity?.display_name || center.id,
      central: true,
      person: identity,
    });
  const distance = new Map<string, number>([[centerId, 0]]);
  const queue = [centerId];
  for (let i = 0; i < queue.length; i++) {
    const id = queue[i];
    edges.forEach((edge) => {
      const adjacent =
        edge.source === id
          ? edge.target
          : edge.target === id
            ? edge.source
            : null;
      if (adjacent && !distance.has(adjacent)) {
        distance.set(adjacent, distance.get(id)! + 1);
        queue.push(adjacent);
      }
    });
  }
  const levels = new Map<number, string[]>();
  data.forEach((_, id) => {
    const level = distance.get(id) ?? 1;
    levels.set(level, [...(levels.get(level) ?? []), id]);
  });
  const nodes: NetworkNode[] = [];
  const widestLevel = Math.max(
    1,
    ...Array.from(levels.values(), (ids) => ids.length),
  );
  const middleY = Math.max(120, 50 + (widestLevel - 1) * 70);
  const roleTasks = center.kind === "task" && rootTask ? [rootTask] : chosen;
  levels.forEach((ids, level) => {
    const column =
      center.kind === "task"
        ? level === 0
          ? 1
          : level === 1
            ? 0
            : level
        : level;
    ids.forEach((id, index) => {
      const node = data.get(id)!;
      if (node.person) {
        const endpoint = node.person.person_id;
        const received = roleTasks.some(
          (task) => task.recipient.person_id === endpoint,
        );
        const sent = roleTasks.some(
          (task) => task.sender.person_id === endpoint,
        );
        node.subtitle = [sent && "发起方", received && "接收方"]
          .filter(Boolean)
          .join(" · ");
      }
      nodes.push({
        id,
        type: "relationship",
        data: node,
        position: {
          x: column === 0 ? 70 : 320 + (column - 1) * 255,
          y:
            middleY +
            (index - (ids.length - 1) / 2) * 140 +
            (ids.length > 1 ? 15 : 0),
        },
        ariaLabel: node.title,
        selectable: true,
      });
    });
  });
  const positioned = new Map(nodes.map((node) => [node.id, node.position]));
  const routedEdges = edges.map((edge) => {
    const rightward =
      positioned.get(edge.target)!.x >= positioned.get(edge.source)!.x;
    const secondary =
      center.kind === "task" &&
      edge.source !== centerId &&
      edge.target !== centerId;
    return {
      ...edge,
      sourceHandle: rightward ? "source-right" : "source-left",
      targetHandle: rightward ? "target-left" : "target-right",
      style: {
        stroke: secondary ? "rgba(168,85,247,.45)" : "rgba(59,130,246,.45)",
        strokeWidth: 1.8,
        strokeDasharray: secondary ? "4 3" : undefined,
      },
    };
  });
  return {
    nodes,
    edges: routedEdges,
    total: related.length,
    shown: chosen.length,
  };
}
