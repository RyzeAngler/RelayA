import type { Edge, Node } from "@xyflow/react";
import type { PersonRef, TaskSummary } from "../../types/api";
import type { NetworkCenter } from "../../state/workspace";

export type NetworkNodeData = {
  kind: "person" | "task";
  title: string;
  central: boolean;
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
      title:
        identity?.display_name || (center.kind === "person" ? "成员" : "任务"),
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
  let previousRadius = 0;
  [...levels.entries()]
    .sort(([a], [b]) => a - b)
    .forEach(([level, ids]) => {
      const radius =
        level === 0
          ? 0
          : Math.max(previousRadius + 260, (ids.length * 280) / (2 * Math.PI));
      previousRadius = radius;
      ids.forEach((id, index) => {
        const angle = (2 * Math.PI * index) / ids.length;
        nodes.push({
          id,
          type: "relationship",
          data: data.get(id)!,
          position: {
            x: Math.cos(angle) * radius,
            y: Math.sin(angle) * radius * 0.42,
          },
          ariaLabel: data.get(id)!.title,
          selectable: true,
        });
      });
    });
  const positioned = new Map(nodes.map((node) => [node.id, node.position]));
  const routedEdges = edges.map((edge) => {
    const source = positioned.get(edge.source)!;
    const target = positioned.get(edge.target)!;
    const dx = target.x - source.x;
    const dy = target.y - source.y;
    const bypassCenter = Math.abs(dx) > 400 && Math.abs(dy) < 90;
    const horizontal = Math.abs(dx) > Math.abs(dy);
    const from = bypassCenter
      ? "top"
      : horizontal
        ? dx > 0
          ? "right"
          : "left"
        : dy > 0
          ? "bottom"
          : "top";
    const to = bypassCenter
      ? "top"
      : horizontal
        ? dx > 0
          ? "left"
          : "right"
        : dy > 0
          ? "top"
          : "bottom";
    return {
      ...edge,
      sourceHandle: `source-${from}`,
      targetHandle: `target-${to}`,
    };
  });
  return {
    nodes,
    edges: routedEdges,
    total: related.length,
    shown: chosen.length,
  };
}
