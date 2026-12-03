import { Fragment, useEffect, useMemo, useRef } from "react";
import { EmptyState } from "../../components/ui";
import type { RoomAgent, RoomMessage, StudioRoom } from "../../types/studio";
import type { ExecutionPlan } from "../../types/studioPlans";
import { PlanGraphCard } from "./PlanGraphCard";
import { MessageCard } from "./MessageCard";
export function MessageTimeline({
  messages,
  agents,
  plans,
  room,
  onDiff,
}: {
  messages: RoomMessage[];
  agents: RoomAgent[];
  plans: ExecutionPlan[];
  room: StudioRoom;
  onDiff: () => void;
}) {
  const panel = useRef<HTMLDivElement>(null);
  const following = useRef(true);
  const byID = useMemo(
    () => new Map(messages.map((message) => [message.id, message])),
    [messages],
  );
  const plansByMessage = useMemo(
    () => new Map(plans.map((plan) => [plan.source_msg_id, plan])),
    [plans],
  );
  const streamSignature = messages
    .map(
      (message) =>
        `${message.id}:${message.status}:${message.content_markdown.length}:${message.trace_steps?.length ?? 0}`,
    )
    .join("|");
  useEffect(() => {
    if (
      following.current &&
      panel.current?.clientHeight &&
      !panel.current.querySelector(".plan-card:focus-within")
    )
      panel.current.scrollTop = panel.current.scrollHeight;
  }, [streamSignature, plans.length]);
  useEffect(() => {
    const node = panel.current;
    if (!node) return;
    const observer = new ResizeObserver(() => {
      if (
        following.current &&
        node.clientHeight &&
        !node.querySelector(".plan-card:focus-within")
      )
        node.scrollTop = node.scrollHeight;
    });
    observer.observe(node);
    return () => observer.disconnect();
  }, []);
  function renderPlan(plan: ExecutionPlan, source?: RoomMessage) {
    return (
      <PlanGraphCard
        key={plan.id}
        plan={plan}
        agents={agents}
        sessionPlans={plans}
        maxRounds={room.max_handoff_hops}
        sourceMessage={source?.content_markdown}
      />
    );
  }
  return (
    <div
      className="studio-timeline"
      ref={panel}
      aria-label="协作消息"
      onScroll={() => {
        const node = panel.current;
        if (node?.clientHeight)
          following.current =
            node.scrollHeight - node.scrollTop - node.clientHeight < 100;
      }}
    >
      {messages.length
        ? messages.map((message) => {
            const plan = plansByMessage.get(message.id);
            return (
              <Fragment key={message.id}>
                <MessageCard
                  retryRoom={
                    !plansByMessage.has(message.reply_to_message_id ?? "")
                      ? room
                      : undefined
                  }
                  message={message}
                  original={
                    message.reply_to_message_id
                      ? byID.get(message.reply_to_message_id)
                      : undefined
                  }
                  agents={agents}
                  onDiff={onDiff}
                />
                {plan && renderPlan(plan, message)}
              </Fragment>
            );
          })
        : !plans.length && (
            <EmptyState
              title={
                agents.length ? "开始本次项目协作" : "添加智能体，开始协作"
              }
            />
          )}
      {plans
        .filter((plan) => !byID.has(plan.source_msg_id))
        .map((plan) => renderPlan(plan))}
    </div>
  );
}
