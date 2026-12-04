import {
  Fragment,
  useCallback,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { flushSync } from "react-dom";
import {
  MarkerType,
  ReactFlow,
  useNodesInitialized,
  useReactFlow,
  useStore,
  type Edge,
  type Node,
  type NodeProps,
  type OnNodesChange,
  type Dimensions,
} from "@xyflow/react";
import {
  RelationshipCanvasTools,
  RelationshipHandles,
  relationshipEdgeTypes,
} from "../../components/RelationshipGraph";
import { useResolvedAppearance } from "../../state/appearance";
import type { PlanNode } from "../../types/studioPlans";
import {
  layoutPlanNodes,
  routeDependency,
  type PlanLayout,
} from "./planGraphLayout";
import "@xyflow/react/dist/style.css";
import "./planCanvas.css";

type TaskVertex = Node<{ card: ReactNode; prerequisites: string[] }, "task">;

function TaskVertexView({ data }: NodeProps<TaskVertex>) {
  return (
    <div className="plan-vertex nopan nodrag">
      <RelationshipHandles />
      {data.card}
      {data.prerequisites.length > 0 && (
        <div className="plan-prerequisites">
          依赖：{data.prerequisites.join("、")}
        </div>
      )}
    </div>
  );
}
const nodeTypes = { task: TaskVertexView };

function dependencyEdges(
  nodes: PlanNode[],
  layout: PlanLayout,
  activeId: string | null,
  edgeLabels?: ReadonlyMap<string, string[]>,
) {
  const edges: Edge[] = [];
  const byId = new Map(nodes.map((node) => [node.id, node]));
  for (const node of nodes) {
    const target = layout.placements.get(node.id)!;
    for (const parentId of node.depends_on ?? []) {
      const source = layout.placements.get(parentId);
      const parent = byId.get(parentId);
      if (!source || !parent) continue;
      const route = routeDependency(source, target, layout.compact);
      const rework =
        parent.verdict === "needs_fix" && node.round > parent.round;
      const highlight = activeId === parentId || activeId === node.id;
      edges.push({
        id: JSON.stringify([parentId, node.id]),
        type: "relationship",
        source: parentId,
        target: node.id,
        sourceHandle: "source-" + route.source,
        targetHandle: "target-" + route.target,
        markerEnd: {
          type: MarkerType.ArrowClosed,
          color: "var(--network-edge)",
        },
        label:
          edgeLabels
            ?.get(JSON.stringify([parentId, node.id]))
            ?.map((path) => path.split("/").pop())
            .join("、") ??
          (rework && !layout.compact
            ? `退回修订 · 第 ${node.round} 轮`
            : undefined),
        labelStyle: { fontSize: 11 },
        labelBgPadding: [6, 4],
        labelBgBorderRadius: 8,
        style: rework ? { strokeDasharray: "4 4" } : undefined,
        className: activeId
          ? highlight
            ? "highlighted-edge"
            : "dimmed-edge"
          : undefined,
        data: {
          flowing: node.status === "running",
          bend: route.bend,
        },
      });
    }
  }
  return edges;
}

type PlanDependenciesProps = {
  nodes: PlanNode[];
  renderNode: (node: PlanNode) => ReactNode;
  edgeLabels?: ReadonlyMap<string, string[]>;
};

export function PlanDependencies({
  nodes,
  renderNode,
  edgeLabels,
}: PlanDependenciesProps) {
  const chain = nodes.every((node, index) =>
    index === 0
      ? !node.depends_on?.length
      : node.depends_on?.length === 1 &&
        node.depends_on[0] === nodes[index - 1].id,
  );
  if (chain)
    return (
      <PlanChain
        nodes={nodes}
        renderNode={renderNode}
        edgeLabels={edgeLabels}
      />
    );
  return (
    <PlanCanvas nodes={nodes} renderNode={renderNode} edgeLabels={edgeLabels} />
  );
}

function PlanChain({ nodes, renderNode, edgeLabels }: PlanDependenciesProps) {
  const viewport = useRef<HTMLDivElement>(null);
  const track = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const canvas = viewport.current!;
    let centeredAt: { left: number; top: number } | undefined;
    const observer = new ResizeObserver(center);
    function center() {
      const maxLeft = canvas.scrollWidth - canvas.clientWidth;
      const maxTop = canvas.scrollHeight - canvas.clientHeight;
      // Keep a manual scroll position, even if the next layout update is live data.
      if (
        centeredAt &&
        (Math.abs(canvas.scrollLeft - Math.min(centeredAt.left, maxLeft)) > 1 ||
          Math.abs(canvas.scrollTop - Math.min(centeredAt.top, maxTop)) > 1)
      ) {
        observer.disconnect();
        return;
      }
      canvas.scrollLeft = maxLeft / 2;
      canvas.scrollTop = maxTop / 2;
      centeredAt = { left: canvas.scrollLeft, top: canvas.scrollTop };
    }
    center();
    observer.observe(canvas);
    observer.observe(track.current!);
    return () => observer.disconnect();
  }, []);

  return (
    <div ref={viewport} className="dag-canvas" aria-label="任务依赖图">
      <div ref={track} className="plan-chain-nodes">
        {nodes.map((node, index) => (
          <Fragment key={node.id}>
            {index > 0 && (
              <span
                className="dag-connector"
                title={edgeLabels
                  ?.get(JSON.stringify([nodes[index - 1].id, node.id]))
                  ?.join("\n")}
              >
                {" "}
                {edgeLabels
                  ?.get(JSON.stringify([nodes[index - 1].id, node.id]))
                  ?.map((path) => path.split("/").pop())
                  .join("、")}{" "}
                →{" "}
              </span>
            )}
            {renderNode(node)}
          </Fragment>
        ))}
      </div>
    </div>
  );
}

function CenterPlanOnLayout({
  sizes,
  userMovedView,
}: {
  sizes: ReadonlyMap<string, Dimensions>;
  userMovedView: { current: boolean };
}) {
  const initialized = useNodesInitialized();
  const width = useStore((state) => state.width);
  const height = useStore((state) => state.height);
  const { fitView } = useReactFlow<TaskVertex>();
  useLayoutEffect(() => {
    if (
      !initialized ||
      !width ||
      !height ||
      !sizes.size ||
      userMovedView.current
    )
      return;
    // Fit after React Flow has applied the measured layout and panel dimensions.
    const frame = requestAnimationFrame(() => {
      if (!userMovedView.current) void fitView({ padding: 0.1, maxZoom: 1 });
    });
    return () => cancelAnimationFrame(frame);
  }, [fitView, height, initialized, sizes, userMovedView, width]);
  return null;
}

function PlanCanvas({ nodes, renderNode, edgeLabels }: PlanDependenciesProps) {
  const element = useRef<HTMLDivElement>(null);
  const userMovedView = useRef(false);
  const graphId = useId();
  const [width, setWidth] = useState(0);
  const [sizes, setSizes] = useState(new Map<string, Dimensions>());
  const [hovered, setHovered] = useState<string | null>(null);
  const [focused, setFocused] = useState<string | null>(null);
  const appearance = useResolvedAppearance();
  const pendingSizes = useRef(new Map<string, Dimensions>());
  const layoutFrame = useRef<number | null>(null);
  // ResizeObserver delivers child measurements during layout. Apply the new
  // canvas dimensions next frame so it cannot invalidate the same delivery.
  const scheduleLayout = useCallback(() => {
    if (layoutFrame.current !== null) return;
    layoutFrame.current = requestAnimationFrame(() => {
      layoutFrame.current = null;
      const canvas = element.current;
      if (!canvas) return;
      const measured = pendingSizes.current;
      pendingSizes.current = new Map();
      // React Flow publishes synchronous store updates during observer delivery.
      // Commit our parent resize in this animation frame, before that delivery.
      flushSync(() => {
        setWidth(canvas.clientWidth);
        if (measured.size === 0) return;
        setSizes((current) => {
          let updated = current;
          for (const [id, size] of measured) {
            const previous = current.get(id);
            if (
              previous?.width === size.width &&
              previous.height === size.height
            )
              continue;
            if (updated === current) updated = new Map(current);
            updated.set(id, size);
          }
          return updated;
        });
      });
    });
  }, []);
  useLayoutEffect(() => {
    const canvas = element.current!;
    setWidth(canvas.clientWidth);
    const observer = new ResizeObserver(scheduleLayout);
    observer.observe(canvas);
    return () => {
      observer.disconnect();
      if (layoutFrame.current !== null)
        cancelAnimationFrame(layoutFrame.current);
      layoutFrame.current = null;
    };
  }, [scheduleLayout]);
  const onNodesChange: OnNodesChange<TaskVertex> = useCallback(
    (changes) => {
      for (const change of changes) {
        if (change.type === "dimensions" && change.dimensions) {
          pendingSizes.current.set(change.id, change.dimensions);
        }
      }
      if (pendingSizes.current.size) scheduleLayout();
    },
    [scheduleLayout],
  );
  const layout = layoutPlanNodes(nodes, width, sizes);
  const titles = new Map(nodes.map((node) => [node.id, node.title]));
  const vertices: TaskVertex[] = nodes.map((node) => {
    const { x, y } = layout.placements.get(node.id)!;
    return {
      id: node.id,
      type: "task",
      position: { x, y },
      measured: sizes.get(node.id),
      style: { width: layout.cardWidth },
      ariaLabel: node.title,
      data: {
        card: renderNode(node),
        prerequisites: layout.compact
          ? (node.depends_on ?? []).map((id) => titles.get(id) ?? id)
          : [],
      },
    };
  });
  const active = hovered ?? focused;
  return (
    <div
      ref={element}
      className="plan-graph relationship-canvas"
      aria-label="任务依赖图"
      style={{ height: layout.height }}
      onClickCapture={(event) => {
        if ((event.target as Element).closest(".react-flow__controls"))
          userMovedView.current = true;
      }}
      onFocusCapture={(event) =>
        setFocused(
          event.target.closest<HTMLElement>(".react-flow__node")?.dataset.id ??
            null,
        )
      }
      onBlurCapture={(event) => {
        if (!event.currentTarget.contains(event.relatedTarget))
          setFocused(null);
      }}
    >
      {width > 0 && (
        <ReactFlow<TaskVertex>
          id={graphId}
          nodes={vertices}
          edges={dependencyEdges(nodes, layout, active, edgeLabels)}
          nodeTypes={nodeTypes}
          edgeTypes={relationshipEdgeTypes}
          onNodesChange={onNodesChange}
          onMoveStart={(event) => {
            if (event) userMovedView.current = true;
          }}
          onNodeMouseEnter={(_, node) => setHovered(node.id)}
          onNodeMouseLeave={() => setHovered(null)}
          colorMode={appearance}
          nodesDraggable={false}
          nodesConnectable={false}
          elementsSelectable={false}
          edgesFocusable={false}
          deleteKeyCode={null}
          zoomOnScroll={false}
          zoomOnDoubleClick={false}
          preventScrolling={false}
          minZoom={0.12}
          maxZoom={1.8}
          ariaLabelConfig={{
            "controls.zoomIn.ariaLabel": "放大",
            "controls.zoomOut.ariaLabel": "缩小",
            "controls.fitView.ariaLabel": "显示全图",
            "controls.ariaLabel": "画布工具",
          }}
          proOptions={{ hideAttribution: true }}
        >
          <CenterPlanOnLayout sizes={sizes} userMovedView={userMovedView} />
          <RelationshipCanvasTools compact />
        </ReactFlow>
      )}
    </div>
  );
}
