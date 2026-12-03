import { ArrowUpRight, Focus } from "lucide-react";
import { Button } from "../../components/ui";
import type { NetworkCenter } from "../../state/workspace";
import type { NetworkNode } from "./model";
export function NetworkFooter({
  graph,
  focused,
  current,
  limit,
  setLimit,
  describeNode,
  recenter,
  onOpenTask,
}: {
  graph: { shown: number; total: number };
  focused?: NetworkNode;
  current: NetworkCenter | null;
  limit: number;
  setLimit: (update: number | ((value: number) => number)) => void;
  describeNode: (node: NetworkNode) => string;
  recenter: (next: NetworkCenter) => void;
  onOpenTask: (id: string) => void;
}) {
  return (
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
                  focused.data.task?.task_id ?? focused.data.person!.person_id,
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
            }}
          >
            打开任务
            <ArrowUpRight size={16} />
          </Button>
        )}
      </div>
    </footer>
  );
}
