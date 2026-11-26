import {
  BaseEdge,
  getBezierPath,
  Handle,
  Position,
  type EdgeProps,
  type NodeProps,
} from "@xyflow/react";
import { FileCode2 } from "lucide-react";
import { Avatar, TaskBadge } from "../../components/ui";
import type { NetworkNode } from "./model";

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

export const networkNodeTypes = { relationship: RelationshipNode };
export const networkEdgeTypes = { relationship: RelationshipEdge };
