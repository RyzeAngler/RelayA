import { useEffect, useMemo, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { useNodesState, type ReactFlowInstance } from "@xyflow/react";
import { queries } from "../../api/queries";
import { isTaskTerminal, taskLabels } from "../../lib/format";
import type { NetworkCenter } from "../../state/workspace";
import { buildNetwork, centerKey, type NetworkNode } from "./model";

export function useNetworkGraph(center: NetworkCenter) {
  const [current, setCurrent] = useState<NetworkCenter | null>(center);
  const [history, setHistory] = useState<NetworkCenter[]>([]);
  const [limit, setLimit] = useState(12);
  const [depth, setDepth] = useState(2);
  const [hovered, setHovered] = useState<string | null>(null);
  const [selection, setSelection] = useState<string | null>(null);
  const [isListView, setIsListView] = useState(false);
  const [search, setSearch] = useState("");
  const [scope, setScope] = useState("all");
  const instance = useRef<ReactFlowInstance<NetworkNode> | null>(null);
  const lastLayout = useRef("");
  const tasks = useQuery({ ...queries.tasks(), enabled: Boolean(center) });
  const local = useQuery(queries.node());
  const team = useQuery(queries.team("", 1));
  const agents = useQuery(queries.agents());
  const member = useQuery({
    ...queries.member(current?.id ?? ""),
    enabled: Boolean(
      center &&
        current?.kind === "person" &&
        current.id !== local.data?.person.person_id,
    ),
  });

  function resetView(next: NetworkCenter) {
    setCurrent(next);
    setDepth(2);
    setIsListView(false);
    setScope("all");
    setLimit(12);
    setSelection(null);
    setHovered(null);
    setSearch("");
  }

  useEffect(() => {
    if (center) {
      resetView(center);
      setHistory([]);
    }
  }, [center]);

  const identity =
    current?.kind === "person"
      ? current.id === local.data?.person.person_id
        ? local.data.person
        : member.data
      : undefined;

  const graph = useMemo(
    () =>
      current
        ? buildNetwork(
            (tasks.data ?? []).filter((task) => {
              if (current.kind === "task" || scope === "all") return true;
              const isEnded = isTaskTerminal(task.status);
              return scope === "closed" ? isEnded : !isEnded;
            }),
            current,
            limit,
            depth,
            identity,
          )
        : { nodes: [], edges: [], total: 0, shown: 0 },
    [tasks.data, current, limit, depth, identity, scope],
  );

  useEffect(() => {
    if (!graph.nodes.some((node) => node.id === selection)) setSelection(null);
    if (!graph.nodes.some((node) => node.id === hovered)) setHovered(null);
  }, [graph.nodes, selection, hovered]);

  const activeNode = [hovered, selection].find((id) =>
    graph.nodes.some((node) => node.id === id),
  );
  const highlightedTasks = new Set(
    graph.edges
      .filter(
        (edge) => edge.source === activeNode || edge.target === activeNode,
      )
      .flatMap((edge) => [edge.source, edge.target])
      .filter((id) => id.startsWith("task:")),
  );
  const edges = graph.edges.map((edge) => ({
    ...edge,
    className: activeNode
      ? highlightedTasks.has(edge.source) || highlightedTasks.has(edge.target)
        ? "highlighted-edge"
        : "dimmed-edge"
      : "",
  }));

  const [nodes, setNodes, onNodesChange] = useNodesState<NetworkNode>([]);
  useEffect(() => {
    if (!current) return;
    const key = [
      centerKey(current),
      ...graph.nodes.map((node) => node.id),
    ].join("|");
    const hasChanged = lastLayout.current !== key;
    setNodes((old) =>
      graph.nodes.map((node) => {
        const personId = node.data.person?.person_id;
        const isLocal = Boolean(
          personId && personId === local.data?.person.person_id,
        );
        const profile = personId
          ? team.data?.items.find((item) => item.person_id === personId)
          : undefined;
        const task = node.data.task;
        const agent =
          task &&
          agents.data?.items.find(
            (item) =>
              (item.current_task_id ?? item.current_task?.task_id) ===
              task.task_id,
          );
        const latency =
          profile?.latency_ms ??
          (isLocal ? local.data?.suxuan.latency_ms : null);
        return {
          ...node,
          selected: node.id === selection,
          data: {
            ...node.data,
            emphasized: selection ? node.id === selection : node.data.central,
            local: isLocal,
            deviceLabel: isLocal ? "本机" : profile?.current_device?.name,
            subtitle: task
              ? [taskLabels[task.status], agent?.display_name]
                  .filter(Boolean)
                  .join(" · ")
              : [latency != null ? `${latency} ms` : "", node.data.subtitle]
                  .filter(Boolean)
                  .join(" · "),
          },
          position: hasChanged
            ? node.position
            : (old.find((item) => item.id === node.id)?.position ??
              node.position),
        };
      }),
    );
    lastLayout.current = key;
  }, [
    graph.nodes,
    current,
    selection,
    setNodes,
    team.data,
    agents.data,
    local.data,
  ]);

  const currentKey = current ? centerKey(current) : "";
  const visibleNodeIds = graph.nodes
    .map((node) => node.id)
    .sort()
    .join(",");
  useEffect(() => {
    if (!currentKey) return;
    const timer = setTimeout(() => {
      const flow = instance.current;
      if (!flow) return;
      const bounds = flow.getNodesBounds(flow.getNodes());
      const stage = document.querySelector(".graph-stage");
      if (
        stage &&
        bounds.x + bounds.width + 30 <= stage.clientWidth &&
        bounds.y + bounds.height + 30 <= stage.clientHeight
      ) {
        void flow.setViewport({ x: 0, y: 0, zoom: 1 });
      } else void flow.fitView({ padding: 0.12, maxZoom: 1 });
    }, 60);
    return () => clearTimeout(timer);
  }, [currentKey, visibleNodeIds]);

  const focused =
    graph.nodes.find((node) => node.id === selection) ??
    graph.nodes.find((node) => node.data.central);
  const matches = graph.nodes.filter((node) =>
    node.data.title
      .toLocaleLowerCase()
      .includes(search.trim().toLocaleLowerCase()),
  );
  const describeNode = (node: NetworkNode) =>
    node.data.task
      ? `${node.data.task.sender.display_name} 发起 · ${node.data.task.recipient.display_name} 执行`
      : `${graph.edges.filter((edge) => edge.source === node.id || edge.target === node.id).length} 条关联`;
  const recenter = (next: NetworkCenter) => {
    if (current && centerKey(current) === centerKey(next)) return;
    if (current) setHistory((items) => [...items, current]);
    resetView(next);
  };

  return {
    current,
    history,
    setHistory,
    limit,
    setLimit,
    depth,
    setDepth,
    hovered,
    setHovered,
    selection,
    setSelection,
    isListView,
    setIsListView,
    search,
    setSearch,
    scope,
    setScope,
    instance,
    tasks,
    local,
    graph,
    edges,
    nodes,
    onNodesChange,
    focused,
    matches,
    describeNode,
    recenter,
    resetView,
  };
}
