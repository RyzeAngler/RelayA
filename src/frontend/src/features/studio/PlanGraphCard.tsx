import type { RoomAgent } from "../../types/studio";
import type { ExecutionPlan } from "../../types/studioPlans";
import { PlanDependencies } from "./PlanDependencies";
import { PlanTaskCard, PlanTaskView } from "./PlanTaskCard";

export function PlanGraphCard({
  plan,
  agents,
  sessionPlans,
  sourceMessage,
}: {
  plan: ExecutionPlan;
  agents: RoomAgent[];
  sessionPlans: ExecutionPlan[];
  sourceMessage?: string;
}) {
  return (
    <article
      className="plan-canvas-content"
      data-plan-id={plan.id}
      aria-label={`计划 ${String(plan.plan_seq).padStart(2, "0")}`}
    >
      <PlanTaskView plan={plan} agents={agents} sessionPlans={sessionPlans}>
        <PlanDependencies
          nodes={plan.nodes}
          renderNode={(node) => (
            <PlanTaskCard
              node={node}
              nodes={plan.nodes}
              sourceMessage={sourceMessage}
            />
          )}
        />
      </PlanTaskView>
    </article>
  );
}
