import { useEffect, useRef } from "react";
import { useQuery } from "@tanstack/react-query";
import { studioQueries } from "../../../api/studioQueries";
import { QueryError } from "../../../components/ui";
import { AntigravityTurn } from "./AntigravityTurn";
import type {
  RoomAgent,
  RoomMessage,
  StreamTrace,
} from "../../../types/studio";

const statusText: Record<RoomMessage["status"], string> = {
  queued: "已排队",
  streaming: "执行中",
  completed: "已完成",
  failed: "失败",
  cancelled: "已停止",
};
const names: Record<string, string> = {
  session_started: "已连接原生会话",
  tool_step: "工具调用",
  completed: "执行结束",
  cancelled: "执行已停止",
  failed: "执行失败",
  raw_usage: "用量",
};

function asRecord(value: unknown): Record<string, unknown> {
  return value && typeof value === "object" && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : {};
}

function ToolEvent({ step }: { step: StreamTrace }) {
  const event = asRecord(step.raw_json);
  const item = asRecord(event.item ?? asRecord(event.params).item);
  const output = [
    item.command,
    item.aggregated_output,
    item.aggregatedOutput,
    step.text,
    step.error,
  ].filter(
    (value): value is string => typeof value === "string" && value.length > 0,
  );
  return (
    <div className="execution-step">
      <div>{step.name || names[step.type] || step.type}</div>
      {output.map((line, i) => (
        <pre key={i}>{line}</pre>
      ))}
      {step.touched_files?.map((file) => (
        <code key={file}>{file}</code>
      ))}
      {step.raw_json != null && (
        <details>
          <summary>事件详情</summary>
          <pre>{JSON.stringify(step.raw_json, null, 2)}</pre>
        </details>
      )}
    </div>
  );
}

function TurnLog({ message }: { message: RoomMessage }) {
  const steps = message.trace_steps ?? [];
  const pieces: (string | StreamTrace)[] = [];
  for (const step of steps) {
    if (step.type === "context_synced") continue;
    if (step.type === "text_delta") {
      const index = pieces.length - 1;
      if (typeof pieces[index] === "string") pieces[index] += step.text ?? "";
      else if (step.text) pieces.push(step.text);
    } else pieces.push(step);
  }
  return (
    <>
      {pieces.map((part, i) =>
        typeof part === "string" ? (
          <pre key={i}>{part}</pre>
        ) : (
          <ToolEvent key={i} step={part} />
        ),
      )}
      {message.content_markdown &&
        !steps.some((step) => step.type === "text_delta") && (
          <pre>{message.content_markdown}</pre>
        )}
    </>
  );
}

export function ExecutionLog({
  agent,
  sessionID,
}: {
  agent: RoomAgent;
  sessionID: string;
}) {
  const query = useQuery(studioQueries.messages(agent.room_id, sessionID));
  const messages = query.data?.messages ?? [];
  const replies = messages.filter(
    (m) => m.sender_agent_id === agent.id && m.sender_kind === "agent",
  );
  const queued = replies.filter((m) => m.status === "queued");
  const current =
    replies.find((m) => m.status === "streaming") ??
    replies.filter((m) => m.status !== "queued").at(-1);
  const isAntigravity = agent.agent_type === "antigravity";
  const visible = isAntigravity
    ? replies.filter((reply) => reply.status !== "queued")
    : current
      ? [current]
      : [];
  const prompts = new Map(
    messages
      .filter((m) => m.sender_kind === "user")
      .map((m) => [m.id, m.content_markdown]),
  );
  const panel = useRef<HTMLDivElement>(null);
  const following = useRef(true);
  useEffect(() => {
    if (following.current && panel.current)
      panel.current.scrollTop = panel.current.scrollHeight;
  }, [
    current?.id,
    current?.trace_steps?.length,
    current?.content_markdown,
    queued.length,
  ]);
  if (query.isError)
    return (
      <QueryError error={query.error} retry={() => void query.refetch()} />
    );
  return (
    <div
      className="execution-log"
      ref={panel}
      aria-label={agent.display_name + " 执行记录"}
      onScroll={() => {
        const el = panel.current;
        if (el)
          following.current =
            el.scrollHeight - el.clientHeight - el.scrollTop < 64;
      }}
    >
      {visible.length ? (
        visible.map((reply) => (
          <section className="execution-turn" key={reply.id}>
            {isAntigravity &&
              reply.reply_to_message_id &&
              prompts.has(reply.reply_to_message_id) && (
                <pre className="execution-prompt">
                  {prompts.get(reply.reply_to_message_id)}
                </pre>
              )}
            <header>
              <strong>{statusText[reply.status]}</strong>
              <time dateTime={reply.created_at}>
                {new Date(reply.created_at).toLocaleTimeString()}
              </time>
            </header>
            {isAntigravity ? (
              <AntigravityTurn message={reply} />
            ) : (
              <TurnLog message={reply} />
            )}
          </section>
        ))
      ) : (
        <div role="status">
          {query.isPending
            ? "正在读取执行记录"
            : queued.length
              ? "等待执行"
              : "等待第一条指令"}
        </div>
      )}
      {queued.length > 0 && (
        <aside>
          {queued.map((reply) => (
            <div key={reply.id}>
              已排队 ·{" "}
              {prompts.get(reply.reply_to_message_id ?? "") ??
                agent.display_name}
            </div>
          ))}
        </aside>
      )}
    </div>
  );
}
