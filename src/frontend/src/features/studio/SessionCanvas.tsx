import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { requestStudio } from "../../api/studioApi";
import type { RoomAgent, RoomMessage, StudioRoom } from "../../types/studio";
import type {
  DeliveryRef,
  ExecutionPlan,
  PlanNode,
} from "../../types/studioPlans";
import { Loading, QueryError } from "../../components/ui";
import { PlanDependencies } from "./PlanDependencies";
import { PlanTaskCard, PlanTaskView } from "./PlanTaskCard";
import { PlanActions, planStatusLabels } from "./PlanDock";

interface CanvasNode {
  id: string;
  execution: string;
  title: string;
  status: PlanNode["status"];
  member_id: string;
  inputs: string[];
  deliveries: DeliveryRef[];
}
interface Canvas {
  nodes: CanvasNode[];
  edges: { from: string; to: string; path: string }[];
}

export function SessionCanvas({
  room,
  plans,
  agents,
  messages,
}: {
  room: StudioRoom;
  plans: ExecutionPlan[];
  agents: RoomAgent[];
  messages: Map<string, RoomMessage>;
}) {
  const [open, setOpen] = useState(false);
  const query = useQuery({
    queryKey: [
      "studio",
      "canvas",
      room.id,
      room.active_session_id,
      plans.map((p) => [p.id, p.revision]),
    ],
    queryFn: ({ signal }) =>
      requestStudio<Canvas>(
        `/rooms/${encodeURIComponent(room.id)}/sessions/${encodeURIComponent(room.active_session_id)}/canvas`,
        { signal },
      ),
    enabled: open,
  });
  if (!plans.length) return null;
  const active = plans.filter((p) =>
    ["draft", "running", "paused"].includes(p.status),
  );
  const originals = new Map<string, { plan: ExecutionPlan; node: PlanNode }>(
    plans.flatMap((plan) =>
      plan.nodes.map(
        (node) => [`${plan.id}/${node.id}`, { plan, node }] as const,
      ),
    ),
  );
  const labels = new Map<string, string[]>();
  const incoming = new Map<string, Set<string>>();
  for (const edge of query.data?.edges ?? []) {
    const pair = JSON.stringify([edge.from, edge.to]);
    labels.set(pair, [...(labels.get(pair) ?? []), edge.path]);
    const from = incoming.get(edge.to) ?? new Set<string>();
    from.add(edge.from);
    incoming.set(edge.to, from);
  }
  const nodes: PlanNode[] = [];
  for (const item of query.data?.nodes ?? []) {
    const owner = originals.get(item.id);
    if (owner)
      nodes.push({
        ...owner.node,
        id: item.id,
        title: item.title,
        status: item.status,
        agent_id: item.member_id,
        deliveries: item.deliveries,
        input_files: item.inputs,
        depends_on: [...(incoming.get(item.id) ?? [])],
      });
  }
  const latest = plans.reduce((last, p) =>
    p.plan_seq > last.plan_seq ? p : last,
  );
  return (
    <>
      <section className="dag-dock" aria-label="协作画布">
        <div className="dag-bar">
          <strong>
            协作画布 ·{" "}
            <span className="badge info">
              {planStatusLabels[latest.status]}
            </span>
          </strong>
          <button
            type="button"
            className="chip-btn"
            data-open-dag
            aria-expanded={open}
            onClick={() => setOpen(!open)}
          >
            {open ? "收起画布" : "展开画布"}
          </button>
        </div>
        {active.map((plan) => (
          <div className="dag-bar" data-execution={plan.id} key={plan.id}>
            <span>{plan.summary || plan.nodes[0]?.title}</span>
            <PlanActions plan={plan} fileSession />
          </div>
        ))}
      </section>
      {open && (
        <section className="plan-canvas-panel" aria-label="协作文件交接">
          <div className="plan-canvas-content">
            {query.isPending ? (
              <Loading label="正在读取协作画布" />
            ) : query.isError ? (
              <QueryError
                error={query.error}
                retry={() => void query.refetch()}
              />
            ) : (
              <PlanDependencies
                nodes={nodes}
                edgeLabels={labels}
                renderNode={(node) => {
                  const owner = originals.get(node.id)!;
                  return (
                    <PlanTaskView
                      plan={owner.plan}
                      agents={agents}
                      sessionPlans={plans}
                    >
                      <PlanTaskCard
                        node={{
                          ...node,
                          id: owner.node.id,
                          depends_on: owner.node.depends_on,
                        }}
                        nodes={owner.plan.nodes}
                        sourceMessage={
                          messages.get(owner.plan.source_msg_id)
                            ?.content_markdown
                        }
                      />
                    </PlanTaskView>
                  );
                }}
              />
            )}
          </div>
        </section>
      )}
    </>
  );
}
