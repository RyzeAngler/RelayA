import { useMutation, useQueryClient } from "@tanstack/react-query";
import { studioQueries } from "../../api/studioQueries";
import { studioPlans } from "../../api/studioPlans";
import { formatErrorMessage } from "../../api/queries";
import { Collapsible } from "@base-ui/react/collapsible";
import { ChevronDown } from "lucide-react";
import { Fragment, useId, useRef, useState } from "react";
import type { RoomAgent, RoomMessage } from "../../types/studio";
import type { ExecutionPlan } from "../../types/studioPlans";
import { AgentIcon } from "./AgentIcon";
import { PlanGraphCard } from "./PlanGraphCard";
import { nodeStatusLabel } from "./PlanTaskCard";

export const planStatusLabels: Record<ExecutionPlan["status"], string> = {
  draft: "待确认",
  running: "执行中",
  paused: "已暂停",
  completed: "已完成",
  canceled: "已取消",
};

export function PlanActions({
  plan,
  fileSession,
}: {
  plan: ExecutionPlan;
  fileSession?: boolean;
}) {
  const client = useQueryClient();
  const { queryKey } = studioQueries.plans(plan.room_id, plan.session_id);
  const mutation = useMutation({
    mutationFn: (action: "confirm" | "cancel") =>
      studioPlans.action(plan, action),
    onSuccess: (updated) => {
      client.setQueryData(
        queryKey,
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
    },
    onSettled: () => client.invalidateQueries({ queryKey }),
  });
  return (
    <div className="plan-bar-actions">
      {plan.status === "draft" && (
        <button
          type="button"
          className="chip-btn"
          disabled={mutation.isPending}
          onClick={() => mutation.mutate("confirm")}
        >
          确认执行
        </button>
      )}
      <button
        type="button"
        className="chip-btn"
        disabled={mutation.isPending}
        onClick={() => mutation.mutate("cancel")}
      >
        {fileSession ? "取消执行" : "取消计划"}
      </button>
      {mutation.isError && (
        <span role="alert" className="error-message">
          {formatErrorMessage(mutation.error)}
        </span>
      )}
    </div>
  );
}

export function PlanDock({
  plans,
  agents,
  messages,
}: {
  plans: ExecutionPlan[];
  agents: RoomAgent[];
  messages: Map<string, RoomMessage>;
}) {
  const [selectedID, setSelectedID] = useState("");
  const [open, setOpen] = useState(false);
  const panelId = useId();
  const toggle = useRef<HTMLButtonElement>(null);
  const ordered = [...plans].sort((a, b) => b.plan_seq - a.plan_seq);
  const plan = ordered.find((entry) => entry.id === selectedID) ?? ordered[0];
  if (!plan) return null;
  const title = `计划 ${plan.plan_seq} · ${plan.nodes.length} 个步骤 · ${new Set(plan.nodes.map((node) => node.agent_id)).size} 位成员`;
  const planLabel = (entry: ExecutionPlan) =>
    `计划 ${entry.plan_seq} · ${planStatusLabels[entry.status]}`;
  return (
    <Collapsible.Root
      className="plan-disclosure"
      open={open}
      onOpenChange={setOpen}
    >
      <section className="dag-dock" aria-label="会话计划">
        <div className="dag-bar">
          <div className="dag-chain">
            {plans.length > 1 ? (
              <select
                className="badge info"
                aria-label="选择计划"
                value={plan.id}
                onChange={(event) => setSelectedID(event.target.value)}
              >
                {ordered.map((entry) => (
                  <option key={entry.id} value={entry.id}>
                    {planLabel(entry)}
                  </option>
                ))}
              </select>
            ) : (
              <span className="badge info">{planLabel(plan)}</span>
            )}
            {plan.nodes.map((node, index) => {
              const agent = agents.find(
                (member) => member.id === node.agent_id,
              );
              return (
                <Fragment key={node.id}>
                  {index > 0 &&
                    node.depends_on?.includes(plan.nodes[index - 1].id) && (
                      <span className="dag-arrow" aria-hidden>
                        →
                      </span>
                    )}
                  <button
                    type="button"
                    className="dag-step"
                    aria-expanded={open}
                    aria-controls={open ? panelId : undefined}
                    onClick={() => setOpen(true)}
                    title={node.title}
                  >
                    <AgentIcon type={agent?.agent_type} size={14} />
                    <span className="mono">
                      {String(index + 1).padStart(2, "0")}
                    </span>
                    <span>{agent?.display_name ?? node.agent_id}</span>
                    <span className="dag-step-status">
                      {nodeStatusLabel(node.status, plan.status)}
                    </span>
                  </button>
                </Fragment>
              );
            })}
          </div>
          {["draft", "running", "paused"].includes(plan.status) && (
            <PlanActions key={plan.id} plan={plan} />
          )}
          <Collapsible.Trigger ref={toggle} className="chip-btn" data-open-dag>
            {open ? "收起画布" : "展开画布"}
            <ChevronDown size={12} aria-hidden="true" />
          </Collapsible.Trigger>
        </div>
      </section>
      <Collapsible.Panel
        id={panelId}
        className="plan-canvas-panel"
        role="region"
        aria-label={title}
        inert={!open}
        onKeyDown={(event) => {
          if (
            event.key === "Escape" &&
            !event.defaultPrevented &&
            event.currentTarget.contains(event.target as Node)
          ) {
            event.stopPropagation();
            setOpen(false);
            toggle.current?.focus({ preventScroll: true });
          }
        }}
      >
        <PlanGraphCard
          key={plan.id}
          plan={plan}
          agents={agents}
          sessionPlans={plans}
          sourceMessage={messages.get(plan.source_msg_id)?.content_markdown}
        />
      </Collapsible.Panel>
    </Collapsible.Root>
  );
}
