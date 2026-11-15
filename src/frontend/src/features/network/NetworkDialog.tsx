import { useEffect, useMemo, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  Background,
  BaseEdge,
  getBezierPath,
  Controls,
  Handle,
  MarkerType,
  Position,
  ReactFlow,
  useNodesState,
  type EdgeProps,
  type NodeProps,
  type ReactFlowInstance,
} from "@xyflow/react";
import {
  ArrowLeft,
  ArrowUpRight,
  FileCode2,
  Focus,
  List,
  Search,
} from "lucide-react";
import { queries } from "../../api/queries";
import {
  Avatar,
  Button,
  IconButton,
  Loading,
  Modal,
  QueryError,
  TaskBadge,
} from "../../components/ui";
import { type NetworkCenter } from "../../state/workspace";
import { buildNetwork, centerKey, type NetworkNode } from "./model";
import "@xyflow/react/dist/style.css";

function RelationshipNode({ data }: NodeProps<NetworkNode>) {
  return (
    <div
      className={`relationship-node ${data.central ? "central" : ""} ${data.kind}`}
    >
      {[Position.Left, Position.Right, Position.Top, Position.Bottom].flatMap(
        (position) =>
          (["source", "target"] as const).map((type) => (
            <Handle
              key={`${type}-${position}`}
              id={`${type}-${position}`}
              type={type}
              position={position}
              isConnectable={false}
            />
          )),
      )}
      {data.kind === "person" ? (
        <Avatar name={data.title} src={data.person?.avatar_url} size="small" />
      ) : (
        <span className="network-task-icon">
          <FileCode2 size={23} strokeWidth={1.6} />
        </span>
      )}
      <div>
        <strong>{data.title}</strong>
        {data.task ? (
          <TaskBadge status={data.task.status} />
        ) : (
          <small>{data.central ? "当前中心" : "成员"}</small>
        )}
      </div>
    </div>
  );
}
const nodeTypes = { relationship: RelationshipNode };

function RelationshipEdge(props: EdgeProps) {
  const [path, labelX, labelY] = getBezierPath(props);
  return (
    <>
      <BaseEdge
        id={props.id}
        path={path}
        markerEnd={props.markerEnd}
        style={props.style}
        label={props.label}
        labelX={labelX}
        labelY={labelY}
        labelStyle={props.labelStyle}
        labelShowBg={props.labelShowBg}
        labelBgStyle={props.labelBgStyle}
        labelBgPadding={props.labelBgPadding}
        labelBgBorderRadius={props.labelBgBorderRadius}
      />
      <circle className="relationship-flow-dot" r="3" aria-hidden="true">
        <animateMotion
          dur="3s"
          repeatCount="indefinite"
          calcMode="linear"
          path={path}
        />
      </circle>
    </>
  );
}
const edgeTypes = { relationship: RelationshipEdge };

export default function NetworkDialog({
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
  const [list, setList] = useState(false);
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
  const openTask = onOpenTask;
  function resetView(next: NetworkCenter) {
    setCurrent(next);
    setDepth(next.kind === "task" ? 1 : 2);
    setList(false);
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
              const ended = [
                "completed",
                "failed",
                "cancelled",
                "rejected",
              ].includes(task.status);
              return scope === "closed" ? ended : !ended;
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
    const changed = lastCenter.current !== key;
    setNodes((old) =>
      graph.nodes.map((node) => ({
        ...node,
        selected: node.id === selection,
        position: changed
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
  const describe = (node: NetworkNode) =>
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
            label={list ? "显示关系图" : "显示关联清单"}
            aria-pressed={list}
            onClick={() => setList(!list)}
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
      ) : list ? (
        <>
          <label className="search-field network-search">
            <Search size={17} />
            <input
              aria-label="查找网络节点"
              placeholder="查找人物或任务"
              value={search}
              onChange={(event) => setSearch(event.target.value)}
            />
          </label>
          <div className="network-list">
            {matches.map((node) => (
              <button
                type="button"
                key={node.id}
                className={`network-list-row ${selection === node.id ? "selected" : ""}`}
                onClick={() => setSelection(node.id)}
              >
                <span>{node.data.kind === "person" ? "成员" : "任务"}</span>
                <span className="network-list-label">
                  <strong>{node.data.title}</strong>
                  <small>{describe(node)}</small>
                </span>
                {node.data.task && <TaskBadge status={node.data.task.status} />}
              </button>
            ))}
            {!matches.length && <p className="empty-inline">没有匹配的节点</p>}
          </div>
        </>
      ) : (
        <div className="network-canvas">
          <ReactFlow<NetworkNode>
            nodes={nodes}
            edges={edges}
            nodeTypes={nodeTypes}
            edgeTypes={edgeTypes}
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
            {focused && `${describe(focused)} · `}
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
                openTask(focused.data.task!.task_id);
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
