import { useState } from "react";
import { Workflow } from "lucide-react";
import { useQueryClient } from "@tanstack/react-query";
import { formatErrorMessage } from "../../api/queries";
import { studioPlans } from "../../api/studioPlans";
import { studioQueries, useStudioMutation } from "../../api/studioQueries";
import { Badge, Button } from "../../components/ui";
import type { RoomAgent } from "../../types/studio";
import type { ExecutionPlan, PlanNode } from "../../types/studioPlans";
import { PlanDependencies } from "./PlanDependencies";
import { PlanNodeEditor } from "./PlanNodeEditor";
import { PlanTaskCard, PlanTaskView } from "./PlanTaskCard";

const planStatuses = {
  draft: { label: "待确认", tone: "neutral" },
  running: { label: "执行中", tone: "violet" },
  paused: { label: "已暂停", tone: "amber" },
  completed: { label: "已完成", tone: "green" },
  canceled: { label: "已取消", tone: "neutral" },
} as const;

type PlanAction =
  | { type: "save" | "confirm" | "cancel" }
  | {
      type: "resume";
      nodeID: string;
      decision: "retry" | "skip";
      note: string;
    };

function NodeIntervention({
  busy,
  resume,
}: {
  busy: boolean;
  resume: (decision: "retry" | "skip", note: string) => void;
}) {
  const [note, setNote] = useState("");
  return (
    <div className="plan-intervention nodrag nopan">
      <label>
        裁决说明
        <textarea
          rows={2}
          value={note}
          onChange={(event) => setNote(event.target.value)}
        />
      </label>
      <div>
        <Button disabled={busy} onClick={() => resume("retry", note.trim())}>
          重试节点
        </Button>
        <Button disabled={busy} onClick={() => resume("skip", note.trim())}>
          跳过节点
        </Button>
      </div>
    </div>
  );
}

export function PlanGraphCard({
  plan,
  agents,
  sessionPlans,
  sourceMessage,
  maxRounds,
}: {
  plan: ExecutionPlan;
  agents: RoomAgent[];
  sessionPlans: ExecutionPlan[];
  sourceMessage?: string;
  maxRounds: number;
}) {
  const client = useQueryClient();
  // Keep the revision the user began editing, even if another window saves a newer draft.
  const [changes, setChanges] = useState<ExecutionPlan | null>(null);
  const [editor, setEditor] = useState<{
    base: ExecutionPlan;
    node: PlanNode;
  } | null>(null);
  const isDraft = plan.status === "draft";
  const draft = isDraft ? (changes ?? plan) : plan;
  const nodes = draft.nodes;
  const planTitle = `计划 ${String(plan.plan_seq).padStart(2, "0")}`;
  const { label, tone } = planStatuses[plan.status];

  function remember(updated: ExecutionPlan) {
    client.setQueryData(
      studioQueries.plans(plan.room_id, plan.session_id).queryKey,
      (snapshot) =>
        snapshot && {
          ...snapshot,
          plans: (snapshot.plans ?? []).map((entry) =>
            entry.id === updated.id && entry.revision <= updated.revision
              ? updated
              : entry,
          ),
        },
    );
  }

  const mutation = useStudioMutation(
    async (action: PlanAction) => {
      if (action.type === "resume")
        return studioPlans.action(plan, "resume", {
          node_id: action.nodeID,
          action: action.decision,
          note: action.note,
        });
      let latest = plan;
      if (
        changes &&
        isDraft &&
        (action.type === "save" || action.type === "confirm")
      ) {
        latest = await studioPlans.edit(changes, changes.nodes);
        remember(latest);
        setChanges(null);
      }
      if (action.type === "save") return latest;
      return studioPlans.action(latest, action.type);
    },
    (updated) => {
      remember(updated);
      setChanges(null);
      setEditor(null);
    },
  );
  const busy = mutation.isPending;
  return (
    <article
      className="surface plan-card"
      aria-label={planTitle}
      data-plan-id={plan.id}
    >
      <header className="plan-heading">
        <span className="plan-heading-icon" aria-hidden="true">
          <Workflow size={21} />
        </span>
        <div className="plan-heading-title">
          <strong>{plan.summary || planTitle}</strong>
          <small>
            {planTitle} · {nodes.length} 个步骤 ·{" "}
            {new Set(nodes.map((node) => node.agent_id)).size} 位成员
          </small>
        </div>
        <Badge tone={tone}>{label}</Badge>
      </header>
      <PlanTaskView
        key={plan.id}
        plan={plan}
        agents={agents}
        sessionPlans={sessionPlans}
      >
        <PlanDependencies
          nodes={nodes}
          renderNode={(node) => (
            <PlanTaskCard
              node={node}
              nodes={nodes}
              sourceMessage={sourceMessage}
              onEdit={
                isDraft && !busy
                  ? () => setEditor({ base: draft, node })
                  : undefined
              }
              intervention={
                plan.status === "paused" &&
                (node.status === "failed" || node.status === "blocked") && (
                  <NodeIntervention
                    busy={busy}
                    resume={(decision, note) =>
                      mutation.mutate({
                        type: "resume",
                        nodeID: node.id,
                        decision,
                        note,
                      })
                    }
                  />
                )
              }
            />
          )}
        />
      </PlanTaskView>
      {(isDraft || plan.status === "running" || plan.status === "paused") && (
        <footer className="plan-actions">
          {isDraft && (
            <Button
              variant="primary"
              disabled={busy}
              onClick={() => mutation.mutate({ type: "confirm" })}
            >
              确认执行
            </Button>
          )}
          {isDraft && changes && (
            <>
              <Button
                disabled={busy}
                onClick={() => mutation.mutate({ type: "save" })}
              >
                保存修改
              </Button>
              <Button disabled={busy} onClick={() => setChanges(null)}>
                撤销编辑
              </Button>
            </>
          )}
          <Button
            variant="ghost"
            disabled={busy}
            onClick={() => mutation.mutate({ type: "cancel" })}
          >
            取消计划
          </Button>
        </footer>
      )}
      {mutation.isError && (
        <p role="alert" className="plan-action-error error-message">
          {formatErrorMessage(mutation.error)}
        </p>
      )}
      {isDraft && editor && (
        <PlanNodeEditor
          original={editor.node}
          nodes={editor.base.nodes}
          agents={agents}
          maxRounds={maxRounds}
          close={() => setEditor(null)}
          apply={(updated) => {
            if (updated !== editor.node)
              setChanges({
                ...editor.base,
                nodes: editor.base.nodes.map((entry) =>
                  entry.id === updated.id ? updated : entry,
                ),
              });
            setEditor(null);
          }}
        />
      )}
    </article>
  );
}
