import { useEffect, useMemo, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { useNodesState, type ReactFlowInstance } from "@xyflow/react";
import { queries } from "../../api/queries";
import { isTaskTerminal } from "../../lib/format";
import type { NetworkCenter } from "../../state/workspace";
import { buildNetwork, centerKey, type NetworkNode } from "./model";

export function useNetworkGraph(center: NetworkCenter) {
  const [current, setCurrent] = useState<NetworkCenter | null>(center);
  const [history, setHistory] = useState<NetworkCenter[]>([]);
  const [limit, setLimit] = useState(12);
  const [depth, setDepth] = useState(center?.kind === "task" ? 1 : 2);
  const [hovered, setHovered] = useState<string | null>(null);
  const [selection, setSelection] = useState<string | null>(null);
  const [isListView, setIsListView] = useState(false);
  const [search, setSearch] = useState("");
  const [scope, setScope] = useState("all");
  const instance = useRef<ReactFlowInstance<NetworkNode> | null>(null);
  const lastCenter = useRef("");
  const tasks = useQuery({ ...queries.tasks(), enabled: Boolean(center) });
  const local = useQuery(queries.node());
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
    setDepth(next.kind === "task" ? 1 : 2);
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
    const key = centerKey(current);
    const hasChanged = lastCenter.current !== key;
    setNodes((old) =>
      graph.nodes.map((node) => ({
        ...node,
        selected: node.id === selection,
        position: hasChanged
          ? node.position
          : (old.find((item) => item.id === node.id)?.position ??
            node.position),
      })),
    );
    lastCenter.current = key;
  }, [graph.nodes, current, selection, setNodes]);

  const currentKey = current ? centerKey(current) : "";
  const visibleNodeIds = graph.nodes
    .map((node) => node.id)
    .sort()
    .join(",");
  useEffect(() => {
    if (!currentKey) return;
    const timer = setTimeout(
      () => void instance.current?.fitView({ padding: 0.18 }),
      60,
    );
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
