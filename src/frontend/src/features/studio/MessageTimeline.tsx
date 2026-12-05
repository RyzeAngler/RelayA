import { DependencyView } from "./DependencyView";
import { TurnDeliveries } from "./TurnDeliveries";
import { useCallback, useLayoutEffect, useMemo, useRef } from "react";
import type { RoomAgent, RoomMessage, StudioRoom } from "../../types/studio";
import type { Run } from "../../types/studioRuns";
import { MessageCard } from "./MessageCard";
export function MessageTimeline({
  messages,
  agents,
  runs,
  room,
}: {
  messages: RoomMessage[];
  agents: RoomAgent[];
  runs: Run[];
  room: StudioRoom;
}) {
  const panel = useRef<HTMLDivElement>(null);
  const following = useRef(true);
  const viewportHeight = useRef(0);
  const byID = useMemo(
    () => new Map(messages.map((message) => [message.id, message])),
    [messages],
  );
  const turnsByMessage = useMemo(
    () =>
      new Map(
        runs.flatMap((run) =>
          run.turns.map((turn) => [turn.message_id, turn] as const),
        ),
      ),
    [runs],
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
      <DependencyView runs={runs} agents={agents} messages={byID} />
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
          <div key={message.id} id={`message-${message.id}`} tabIndex={-1}>
            <MessageCard
              message={message}
              agents={agents}
              turn={turnsByMessage.get(message.id)}
              memoryRoom={room}
            />
            {turnsByMessage.get(message.id)?.deliveries?.length ? (
              <TurnDeliveries
                roomID={room.id}
                turn={turnsByMessage.get(message.id)!}
              />
            ) : null}
          </div>
        ))}
      </div>
    </>
  );
}
