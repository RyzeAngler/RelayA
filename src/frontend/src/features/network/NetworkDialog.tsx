import "../hub.css";
import { useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Controls, ReactFlow } from "@xyflow/react";
import { ArrowLeft, Focus, List, SlidersHorizontal } from "lucide-react";
import { queries } from "../../api/queries";
import { IconButton, Loading, QueryError } from "../../components/ui";
import { type NetworkCenter } from "../../state/workspace";
import { type NetworkNode } from "./model";
import { networkNodeTypes, networkEdgeTypes } from "./NetworkGraphElements";
import { NetworkFooter } from "./NetworkFooter";
import { NetworkListView } from "./NetworkListView";
import "@xyflow/react/dist/style.css";

import { useNetworkGraph } from "./useNetworkGraph";
import { useResolvedAppearance } from "../../state/appearance";

export function NetworkPage({
  center,
  onOpenTask,
}: {
  center: NetworkCenter | null;
  onOpenTask: (id: string) => void;
}) {
  const local = useQuery(queries.node());
  const personID = local.data?.person.person_id;
  const resolved = useMemo<NetworkCenter | null>(
    () => center ?? (personID ? { kind: "person", id: personID } : null),
    [center, personID],
  );
  if (local.isError && !resolved)
    return (
      <QueryError error={local.error} retry={() => void local.refetch()} />
    );
  if (!resolved) return <Loading />;
  return <NetworkGraph center={resolved} onOpenTask={onOpenTask} />;
}

function NetworkGraph({
  center,
  onOpenTask,
}: {
  center: NetworkCenter;
  onOpenTask: (id: string) => void;
}) {
  const appearance = useResolvedAppearance();
  const [toolsOpen, setToolsOpen] = useState(false);
  const {
    current,
    history,
    setHistory,
    limit,
    setLimit,
    depth,
    setDepth,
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
  } = useNetworkGraph(center);
  return (
    <section
      className="graph-stage"
      aria-label="协作图谱"
      onContextMenu={(event) => {
        event.preventDefault();
        setToolsOpen(true);
      }}
      onKeyDown={(event) => {
        if (event.key === "Escape") {
          setToolsOpen(false);
          setIsListView(false);
        }
      }}
    >
      <button
        type="button"
        className="hub-graph-tools-trigger"
        aria-label="图谱操作"
        aria-expanded={toolsOpen}
        onClick={() => {
          if (toolsOpen) setIsListView(false);
          setToolsOpen(!toolsOpen);
        }}
      >
        <SlidersHorizontal size={15} />
      </button>
      {toolsOpen && (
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
                  duration: window.matchMedia(
                    "(prefers-reduced-motion: reduce)",
                  ).matches
                    ? 0
                    : 200,
                })
              }
            >
              <Focus />
            </IconButton>
          </div>
        </div>
      )}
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
        <div className="hub-graph-canvas relationship-canvas">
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
            onNodeDoubleClick={(_, node) => {
              if (node.data.task) {
                onOpenTask(node.data.task.task_id);
                return;
              }
              recenter({
                kind: node.data.kind,
                id:
                  node.data.person?.person_id ??
                  node.id.slice(node.id.indexOf(":") + 1),
              });
            }}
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
            colorMode={appearance}
            proOptions={{ hideAttribution: true }}
            defaultViewport={{ x: 0, y: 0, zoom: 1 }}
            zoomOnDoubleClick={false}
            minZoom={0.15}
            maxZoom={1.6}
            nodesConnectable={false}
            deleteKeyCode={null}
          >
            {toolsOpen && <Controls showInteractive={false} />}
          </ReactFlow>
        </div>
      )}
      {toolsOpen && (
        <NetworkFooter
          graph={graph}
          focused={focused}
          current={current}
          limit={limit}
          setLimit={setLimit}
          describeNode={describeNode}
          recenter={recenter}
          onOpenTask={onOpenTask}
        />
      )}
    </section>
  );
}
