import {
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
          rework && !layout.compact
            ? `退回修订 · 第 ${node.round} 轮`
            : undefined,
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

export function PlanDependencies({
  nodes,
  renderNode,
}: {
  nodes: PlanNode[];
  renderNode: (node: PlanNode) => ReactNode;
}) {
  if (nodes.length < 2) return nodes[0] ? renderNode(nodes[0]) : null;
  return <PlanCanvas nodes={nodes} renderNode={renderNode} />;
}

function PlanCanvas({
  nodes,
  renderNode,
}: {
  nodes: PlanNode[];
  renderNode: (node: PlanNode) => ReactNode;
}) {
  const element = useRef<HTMLDivElement>(null);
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
          edges={dependencyEdges(nodes, layout, active)}
          nodeTypes={nodeTypes}
          edgeTypes={relationshipEdgeTypes}
          onNodesChange={onNodesChange}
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
          <RelationshipCanvasTools compact />
        </ReactFlow>
      )}
    </div>
  );
}
