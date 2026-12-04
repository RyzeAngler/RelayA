import {
  BaseEdge,
  getStraightPath,
  type EdgeProps,
  type NodeProps,
} from "@xyflow/react";
import { RelationshipHandles } from "../../components/RelationshipGraph";

import type { NetworkNode } from "./model";

function RelationshipNode({ data }: NodeProps<NetworkNode>) {
  return (
    <div
      className={`graph-node ${data.emphasized ? "center" : ""}`}
      data-center={data.central}
      data-kind={data.kind}
    >
      <RelationshipHandles />
      <div
        className="aura"
        style={{
          background: data.task
            ? data.task.status === "completed"
              ? "var(--ok)"
              : data.task.status === "running"
                ? "var(--info)"
                : "var(--warn)"
            : data.local
              ? "var(--info)"
              : "var(--ok)",
        }}
      />
      <div className="mono hub-node-kind">
        {data.kind === "person" ? "MEMBER" : "TASK"}
      </div>
      <strong>
        {data.task && `${data.task.task_id} `}
        {data.title}
        {data.deviceLabel && ` (${data.deviceLabel})`}
      </strong>
      {data.subtitle && (
        <div className="mono hub-node-sub">{data.subtitle}</div>
      )}
    </div>
  );
}

function NetworkEdge(props: EdgeProps) {
  const [path] = getStraightPath(props);
  return <BaseEdge id={props.id} path={path} style={props.style} />;
}

export const networkNodeTypes = { relationship: RelationshipNode };
export const networkEdgeTypes = { relationship: NetworkEdge };
