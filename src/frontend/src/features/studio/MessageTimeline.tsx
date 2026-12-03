import { useEffect, useMemo, useRef } from "react";
import { EmptyState } from "../../components/ui";
import type { RoomAgent, RoomMessage } from "../../types/studio";
import { MessageCard } from "./MessageCard";
export function MessageTimeline({
  messages,
  agents,
  onDiff,
}: {
  messages: RoomMessage[];
  agents: RoomAgent[];
  onDiff: () => void;
}) {
  const panel = useRef<HTMLDivElement>(null);
  const following = useRef(true);
  const byID = useMemo(
    () => new Map(messages.map((message) => [message.id, message])),
    [messages],
  );
  const streamSignature = messages
    .map(
      (message) =>
        `${message.id}:${message.status}:${message.content_markdown.length}:${message.trace_steps?.length ?? 0}`,
    )
    .join("|");
  useEffect(() => {
    if (following.current && panel.current?.clientHeight)
      panel.current.scrollTop = panel.current.scrollHeight;
  }, [streamSignature]);
  useEffect(() => {
    const node = panel.current;
    if (!node) return;
    const observer = new ResizeObserver(() => {
      if (following.current && node.clientHeight)
        node.scrollTop = node.scrollHeight;
    });
    observer.observe(node);
    return () => observer.disconnect();
  }, []);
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
      {messages.length ? (
        messages.map((message) => (
          <MessageCard
            key={message.id}
            message={message}
            original={
              message.reply_to_message_id
                ? byID.get(message.reply_to_message_id)
                : undefined
            }
            agents={agents}
            onDiff={onDiff}
          />
        ))
      ) : (
        <EmptyState
          title={agents.length ? "开始本次项目协作" : "添加智能体，开始协作"}
        />
      )}
    </div>
  );
}
