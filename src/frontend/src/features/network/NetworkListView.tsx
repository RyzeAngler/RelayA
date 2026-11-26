import { Search } from "lucide-react";
import { TaskBadge } from "../../components/ui";
import type { NetworkNode } from "./model";

export function NetworkListView({
  nodes,
  search,
  selection,
  describeNode,
  onSearchChange,
  onSelect,
}: {
  nodes: NetworkNode[];
  search: string;
  selection: string | null;
  describeNode: (node: NetworkNode) => string;
  onSearchChange: (value: string) => void;
  onSelect: (nodeId: string) => void;
}) {
  return (
    <>
      <label className="search-field network-search">
        <Search size={17} />
        <input
          aria-label="查找网络节点"
          placeholder="查找人物或任务"
          value={search}
          onChange={(event) => onSearchChange(event.target.value)}
        />
      </label>
      <div className="network-list">
        {nodes.map((node) => (
          <button
            type="button"
            key={node.id}
            className={`network-list-row ${selection === node.id ? "selected" : ""}`}
            onClick={() => onSelect(node.id)}
          >
            <span>{node.data.kind === "person" ? "成员" : "任务"}</span>
            <span className="network-list-label">
              <strong>{node.data.title}</strong>
              <small>{describeNode(node)}</small>
            </span>
            {node.data.task && <TaskBadge status={node.data.task.status} />}
          </button>
        ))}
        {!nodes.length && <p className="empty-inline">没有匹配的节点</p>}
      </div>
    </>
  );
}
