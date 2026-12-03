import { useId } from "react";
import {
  Background,
  BaseEdge,
  Controls,
  getBezierPath,
  getSmoothStepPath,
  Handle,
  Position,
  type Edge,
  type EdgeProps,
} from "@xyflow/react";

export function RelationshipHandles() {
  return [Position.Left, Position.Right, Position.Top, Position.Bottom].flatMap(
    (position) =>
      (["source", "target"] as const).map((type) => (
        <Handle
          key={type + position}
          id={type + "-" + position}
          type={type}
          position={position}
          isConnectable={false}
        />
      )),
  );
}

type Relationship = Edge<{
  flowing?: boolean;
  bend?: { centerY?: number; offset?: number };
}>;

function RelationshipEdge(props: EdgeProps<Relationship>) {
  const [path, labelX, labelY] = props.data?.bend
    ? getSmoothStepPath({ ...props, ...props.data.bend, borderRadius: 12 })
    : getBezierPath(props);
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
      {props.data?.flowing !== false && (
        <circle className="relationship-flow-dot" r="3" aria-hidden="true">
          <animateMotion
            dur="3s"
            repeatCount="indefinite"
            calcMode="linear"
            path={path}
          />
        </circle>
      )}
    </>
  );
}

export const relationshipEdgeTypes = { relationship: RelationshipEdge };

export function RelationshipCanvasTools({
  compact = false,
}: {
  compact?: boolean;
}) {
  const patternId = useId();
  return (
    <>
      <Background
        id={patternId}
        gap={compact ? 16 : 24}
        size={1}
        color="var(--network-dots)"
      />
      <Controls
        showInteractive={false}
        orientation={compact ? "horizontal" : "vertical"}
        position={compact ? "bottom-right" : "bottom-left"}
        fitViewOptions={compact ? { padding: 0.1, maxZoom: 1 } : undefined}
      />
    </>
  );
}
