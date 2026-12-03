import type { NodeProps } from "@xyflow/react";
import { RelationshipHandles } from "../../components/RelationshipGraph";
import { FileCode2 } from "lucide-react";
import { Avatar, TaskBadge } from "../../components/ui";
import type { NetworkNode } from "./model";

function RelationshipNode({ data }: NodeProps<NetworkNode>) {
  return (
    <div
      className={`relationship-node ${data.central ? "central" : ""} ${data.kind}`}
    >
      <RelationshipHandles />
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

export const networkNodeTypes = { relationship: RelationshipNode };
