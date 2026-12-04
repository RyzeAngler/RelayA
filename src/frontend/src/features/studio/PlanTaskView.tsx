import { WorkspaceDialog } from "./WorkspaceDialog";
import {
  createContext,
  useContext,
  useMemo,
  useState,
  type ReactNode,
} from "react";
import { useQuery } from "@tanstack/react-query";
import { Loading, QueryError } from "../../components/ui";
import type { RoomAgent } from "../../types/studio";
import type { ExecutionPlan } from "../../types/studioPlans";
import { MessageContent } from "./MessageContent";
import {
  indexPlanArtifacts,
  artifactPath,
  isRawArtifact,
  splitArtifactDocument,
  planArtifactQuery,
  hasArtifactReceipt,
  type PlanArtifact,
} from "./planArtifacts";

export type TaskPort = "input" | "output";
interface TaskView {
  plan: ExecutionPlan;
  agents: Map<string, RoomAgent>;
  artifacts: Map<string, PlanArtifact>;
  expanded: ReadonlySet<string>;
  toggle: (key: string) => void;
  preview: (artifact: PlanArtifact) => void;
}
const TaskViewContext = createContext<TaskView | null>(null);

export function usePlanTaskView() {
  const context = useContext(TaskViewContext);
  if (!context) throw new Error("PlanTaskCard requires PlanTaskView");
  return context;
}

function ArtifactContent({ artifact }: { artifact: PlanArtifact }) {
  const result = useQuery(planArtifactQuery(artifact));
  if (result.isError)
    return (
      <QueryError error={result.error} retry={() => void result.refetch()} />
    );
  if (result.isPending) return <Loading label="正在读取产物" />;
  if (isRawArtifact(artifact))
    return (
      <pre className="artifact-raw">
        <code>{result.data.content}</code>
      </pre>
    );
  const { body, metadata } = splitArtifactDocument(result.data.content);
  return (
    <>
      <MessageContent content={body} />
      {metadata && (
        <details className="plan-artifact-metadata">
          <summary>产物信息</summary>
          <code>{artifactPath(artifact)}</code>
          <pre>{metadata}</pre>
        </details>
      )}
    </>
  );
}

export function PlanTaskView({
  plan,
  sessionPlans,
  agents,
  children,
}: {
  plan: ExecutionPlan;
  sessionPlans: ExecutionPlan[];
  agents: RoomAgent[];
  children: ReactNode;
}) {
  const members = useMemo(
    () => new Map(agents.map((agent) => [agent.id, agent])),
    [agents],
  );
  const artifacts = useMemo(
    () => indexPlanArtifacts(plan, sessionPlans),
    [plan, sessionPlans],
  );
  const [expanded, setExpanded] = useState<Set<string>>(() => new Set());
  const [preview, setPreview] = useState<PlanArtifact | null>(null);
  const latest = preview && artifacts.get(artifactPath(preview).toLowerCase());
  const sameReceipt =
    latest &&
    preview &&
    latest.plan.id === preview.plan.id &&
    latest.node.id === preview.node.id &&
    latest.sha256 === preview.sha256 &&
    latest.node.message_id === preview.node.message_id &&
    hasArtifactReceipt(latest.node);
  function toggle(key: string) {
    setExpanded((current) => {
      const next = new Set(current);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });
  }
  return (
    <TaskViewContext.Provider
      value={{
        plan,
        agents: members,
        artifacts,
        expanded,
        toggle,
        preview: setPreview,
      }}
    >
      {children}
      {preview && (
        <WorkspaceDialog
          title={preview.path?.split("/").pop() ?? preview.node.title}
          className="plan-artifact-preview"
          onClose={() => setPreview(null)}
        >
          <div className="studio-artifact-body">
            {sameReceipt ? (
              <ArtifactContent artifact={latest} />
            ) : (
              <p role="status">这份产物的回执已更新，请重新打开节点输出。</p>
            )}
          </div>
        </WorkspaceDialog>
      )}
    </TaskViewContext.Provider>
  );
}
