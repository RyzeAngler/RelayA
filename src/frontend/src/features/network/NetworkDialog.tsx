import { useEffect, useMemo, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  Background,
  Controls,
  MarkerType,
  ReactFlow,
  useNodesState,
  type ReactFlowInstance,
} from "@xyflow/react";
import { ArrowLeft, ArrowUpRight, Focus, List } from "lucide-react";
import { queries } from "../../api/queries";
import {
  Button,
  IconButton,
  Loading,
  Modal,
  QueryError,
} from "../../components/ui";
import { isTaskTerminal } from "../../lib/format";
import { type NetworkCenter } from "../../state/workspace";
import { buildNetwork, centerKey, type NetworkNode } from "./model";
import { networkEdgeTypes, networkNodeTypes } from "./NetworkGraphElements";
import { NetworkListView } from "./NetworkListView";
import "@xyflow/react/dist/style.css";

export function NetworkDialog({
  center,
  onClose,
  onOpenTask,
}: {
  center: NetworkCenter | null;
  onClose: () => void;
  onOpenTask: (id: string) => void;
}) {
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

  return (
    <Modal
      open={Boolean(center)}
      onClose={onClose}
      title={
        center?.kind === "person" && center.id === local.data?.person.person_id
          ? "我的协作网络"
          : "协作关系"
      }
      className="network-dialog"
    >
      <div className="network-toolbar">
        <div className="button-row">
          {current?.kind === "person" && (
            <label className="network-depth">
              <span className="visually-hidden">网络任务范围</span>
              <select
                value={scope}
                onChange={(event) => {
                  setScope(event.target.value);
                  setSelection(null);
                  setHovered(null);
                }}
              >
                <option value="all">全部任务</option>
                <option value="active">进行中的任务</option>
                <option value="closed">已结束的任务</option>
              </select>
            </label>
          )}
          {history.length > 0 && (
            <IconButton
              label="返回上一个中心"
              onClick={() => {
                const previous = history.at(-1);
                if (previous) {
                  resetView(previous);
                  setHistory((items) => items.slice(0, -1));
                }
              }}
            >
              <ArrowLeft />
            </IconButton>
          )}
          {current?.kind === "person" && (
            <strong>
              {graph.nodes.find((node) => node.data.central)?.data.title}
            </strong>
          )}
        </div>
        <div className="button-row">
          <label className="network-depth">
            <span className="visually-hidden">关联范围</span>
            <select
              value={depth}
              onChange={(event) => setDepth(Number(event.target.value))}
            >
              <option value={1}>
                {current?.kind === "task"
                  ? "当前任务"
                  : current?.id === local.data?.person.person_id
                    ? "我的任务"
                    : "该成员的任务"}
              </option>
              <option value={2}>
                {current?.kind === "task" ? "关联任务" : "展开协作成员"}
              </option>
            </select>
          </label>
          <IconButton
            label={isListView ? "显示关系图" : "显示关联清单"}
            aria-pressed={isListView}
            onClick={() => setIsListView(!isListView)}
          >
            <List />
          </IconButton>
          <IconButton
            label="适应全部节点"
            onClick={() =>
              void instance.current?.fitView({
                padding: 0.18,
                duration: window.matchMedia("(prefers-reduced-motion: reduce)")
                  .matches
                  ? 0
                  : 200,
              })
            }
          >
            <Focus />
          </IconButton>
        </div>
      </div>
      {tasks.isError && (
        <QueryError error={tasks.error} retry={() => void tasks.refetch()} />
      )}
      {tasks.isPending ? (
        <Loading />
      ) : isListView ? (
        <NetworkListView
          nodes={matches}
          search={search}
          selection={selection}
          describeNode={describeNode}
          onSearchChange={setSearch}
          onSelect={setSelection}
        />
      ) : (
        <div className="network-canvas">
          <ReactFlow<NetworkNode>
            nodes={nodes}
            edges={edges}
            nodeTypes={networkNodeTypes}
            edgeTypes={networkEdgeTypes}
            onNodesChange={onNodesChange}
            onInit={(value) => {
              instance.current = value;
            }}
            onNodeClick={(_, node) => setSelection(node.id)}
            onNodeMouseEnter={(_, node) => setHovered(node.id)}
            onNodeMouseLeave={() => setHovered(null)}
            onPaneClick={() => {
              setSelection(null);
              setHovered(null);
            }}
            onNodeDoubleClick={(_, node) =>
              recenter({
                kind: node.data.kind,
                id:
                  node.data.task?.task_id ??
                  node.data.person?.person_id ??
                  node.id.slice(node.id.indexOf(":") + 1),
              })
            }
            onKeyDown={(event) => {
              if (
                event.key === "Enter" &&
                event.target instanceof HTMLElement
              ) {
                const id = event.target
                  .closest("[data-id]")
                  ?.getAttribute("data-id");
                if (id) setSelection(id);
              }
            }}
            fitView
            fitViewOptions={{ padding: 0.18 }}
            nodeOrigin={[0.5, 0.5]}
            minZoom={0.15}
            maxZoom={1.6}
            nodesConnectable={false}
            defaultEdgeOptions={{
              markerEnd: {
                type: MarkerType.ArrowClosed,
                width: 15,
                height: 15,
                color: "#a6a3aa",
              },
            }}
            deleteKeyCode={null}
          >
            <Background gap={24} size={1} color="#b7b3ba" />
            <Controls showInteractive={false} />
          </ReactFlow>
        </div>
      )}
      <footer className="network-footer">
        <div>
          {focused && (current?.kind === "person" || !focused.data.central) && (
            <strong>{focused.data.title}</strong>
          )}
          <span className="muted">
            {focused && `${describeNode(focused)} · `}
            {graph.shown} / {graph.total} 个任务
          </span>
        </div>
        <div className="button-row">
          {limit > 12 && (
            <Button variant="ghost" onClick={() => setLimit(12)}>
              收起扩展
            </Button>
          )}
          {graph.shown < graph.total && (
            <Button
              onClick={() => {
                setLimit((value) => value + 12);
              }}
            >
              展开更多
            </Button>
          )}
          {focused && !focused.data.central && (
            <Button
              onClick={() =>
                recenter({
                  kind: focused.data.kind,
                  id:
                    focused.data.task?.task_id ??
                    focused.data.person!.person_id,
                })
              }
            >
              <Focus size={16} />
              以此为中心
            </Button>
          )}
          {focused?.data.task && (
            <Button
              variant="primary"
              onClick={() => {
                onOpenTask(focused.data.task!.task_id);
                onClose();
              }}
            >
              打开任务
              <ArrowUpRight size={16} />
            </Button>
          )}
        </div>
      </footer>
    </Modal>
  );
}
