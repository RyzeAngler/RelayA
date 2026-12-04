import { SessionCanvas } from "./SessionCanvas";
import { fileSession } from "../../api/studioMemory";
import { useCallback, useLayoutEffect, useMemo, useRef } from "react";
import type { RoomAgent, RoomMessage, StudioRoom } from "../../types/studio";
import type { ExecutionPlan } from "../../types/studioPlans";
import { PlanDock } from "./PlanDock";
import { MessageCard } from "./MessageCard";
export function MessageTimeline({
  messages,
  agents,
  plans,
  room,
}: {
  messages: RoomMessage[];
  agents: RoomAgent[];
  plans: ExecutionPlan[];
  room: StudioRoom;
}) {
  const panel = useRef<HTMLDivElement>(null);
  const following = useRef(true);
  const viewportHeight = useRef(0);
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
  const syncViewport = useCallback(() => {
    const node = panel.current;
    if (!node?.clientHeight) return;
    viewportHeight.current = node.clientHeight;
    if (following.current) node.scrollTop = node.scrollHeight;
  }, []);
  useLayoutEffect(syncViewport, [streamSignature, syncViewport]);
  useLayoutEffect(() => {
    const node = panel.current;
    if (!node) return;
    const observer = new ResizeObserver(syncViewport);
    observer.observe(node);
    return () => observer.disconnect();
  }, [syncViewport]);
  return (
    <>
      {fileSession(room.active_session_id) ? (
        <SessionCanvas
          room={room}
          plans={plans}
          agents={agents}
          messages={byID}
        />
      ) : (
        <PlanDock plans={plans} agents={agents} messages={byID} />
      )}
      <div
        className="timeline"
        ref={panel}
        aria-label="协作消息"
        onScroll={({ currentTarget: node }) => {
          // A resize can dispatch scroll before ResizeObserver delivers the new height.
          if (node.clientHeight !== viewportHeight.current) return;
          following.current =
            node.scrollHeight - node.scrollTop - node.clientHeight < 100;
        }}
      >
        {messages.map((message) => (
          <MessageCard
            key={message.id}
            message={message}
            agents={agents}
            memoryRoom={fileSession(room.active_session_id) ? room : undefined}
            retryRoom={
              !plansByMessage.has(message.reply_to_message_id ?? "")
                ? room
                : undefined
            }
            original={
              message.reply_to_message_id
                ? byID.get(message.reply_to_message_id)
                : undefined
            }
          />
        ))}
      </div>
    </>
  );
}
