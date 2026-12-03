import { memo, useMemo } from "react";
import { displayMentions, encodeMention } from "./composerModel";
import { MessageContent } from "./MessageContent";
import { useStudioMutation } from "../../api/studioQueries";
import { formatErrorMessage } from "../../api/queries";
import { submitPlanDraft } from "./submitPlanDraft";
import { AlertTriangle, FileDiff } from "lucide-react";
import { Badge, Button } from "../../components/ui";
import { formatRelativeTime } from "../../lib/format";
import {
  adapterToneClass,
  type RoomAgent,
  type StudioRoom,
  type RoomMessage,
  type StreamTrace,
} from "../../types/studio";

const statusNames = {
  queued: "已排队",
  streaming: "执行中",
  completed: "已完成",
  failed: "失败",
  cancelled: "已停止",
};

const HIDDEN_TRACE_TYPES = new Set(["context_synced", "text_delta"]);

const TraceStepItem = memo(function TraceStepItem({
  trace,
  index,
}: {
  trace: StreamTrace;
  index: number;
}) {
  const formattedRaw = useMemo(
    () =>
      trace.raw_json !== undefined
        ? JSON.stringify(trace.raw_json, null, 2)
        : undefined,
    [trace.raw_json],
  );
  return (
    <details className="trace-step">
      <summary>
        <span>{trace.type}</span>
        {trace.name && <strong>{trace.name}</strong>}
        {trace.capability_kind && <Badge>{trace.capability_kind}</Badge>}
      </summary>
      {trace.text && <p>{trace.text}</p>}
      {trace.error && <p className="error-message">{trace.error}</p>}
      {trace.touched_files?.map((file, fileIndex) => (
        <code key={`${index}-${fileIndex}-${file}`}>{file}</code>
      ))}
      {formattedRaw !== undefined && <pre>{formattedRaw}</pre>}
    </details>
  );
});

export const MessageCard = memo(function MessageCard({
  message,
  original,
  retryRoom,
  agents,
  onDiff,
}: {
  message: RoomMessage;
  original?: RoomMessage;
  retryRoom?: StudioRoom;
  agents: RoomAgent[];
  onDiff: () => void;
}) {
  const agent = agents.find((value) => value.id === message.sender_agent_id);
  const traces = useMemo(
    () =>
      (message.trace_steps ?? []).filter(
        (step) => !HIDDEN_TRACE_TYPES.has(step.type),
      ),
    [message.trace_steps],
  );
  const liveStep =
    message.status === "streaming"
      ? [...traces].reverse().find((step) => step.type === "tool_step")
      : undefined;
  const retry = useStudioMutation(() => {
    if (!original || !agent || !retryRoom)
      throw new Error("找不到原指令或接收成员");
    return submitPlanDraft(
      retryRoom,
      encodeMention(agent) + " " + original.content_markdown,
      { readOnly: original.no_file_edit_requested },
    );
  });
  const senderLabel =
    message.sender_kind === "user"
      ? "我"
      : (agent?.display_name ??
        (message.sender_kind === "agent" ? "已移出智能体" : "系统"));
  const avatarText =
    message.sender_kind === "user"
      ? "我"
      : agent?.display_name
        ? agent.display_name.slice(0, 1)
        : message.sender_kind === "agent"
          ? "智"
          : "系";
  const avatarClass =
    message.sender_kind === "user"
      ? "user"
      : agent?.agent_type
        ? adapterToneClass(agent.agent_type)
        : "user";
  return (
    <article
      className={`studio-message ${message.sender_kind === "user" ? "user-message inset" : "surface"}`}
      aria-label={
        message.sender_kind === "user" ? "我的消息" : `${senderLabel}的消息`
      }
    >
      <header className="message-head">
        <div className="message-identity">
          {message.sender_kind !== "user" && (
            <span className={`agent-letter ${avatarClass}`}>{avatarText}</span>
          )}
          <strong>{senderLabel}</strong>
          {message.sender_kind === "agent" && (
            <Badge
              tone={
                message.status === "failed"
                  ? "red"
                  : message.status === "streaming"
                    ? "violet"
                    : message.status === "completed"
                      ? "green"
                      : "neutral"
              }
            >
              {statusNames[message.status]}
            </Badge>
          )}
        </div>
        <time dateTime={message.created_at} title={message.created_at}>
          {formatRelativeTime(message.created_at)}
        </time>
      </header>
      {traces.length > 0 && (
        <details className="trace-box">
          <summary>
            {liveStep
              ? (liveStep.name || liveStep.capability_kind || "工具执行") +
                " · "
              : ""}
            {traces.length} 条执行记录
            {message.touched_files?.length
              ? ` · 改动 ${message.touched_files.length} 个文件`
              : ""}
          </summary>
          <div className="trace-details">
            {traces.map((trace, index) => (
              <TraceStepItem key={index} trace={trace} index={index} />
            ))}
          </div>
        </details>
      )}
      <MessageContent
        content={
          message.sender_kind === "user"
            ? displayMentions(message.content_markdown)
            : message.content_markdown
        }
      />
      {message.status === "streaming" &&
        !message.content_markdown &&
        !liveStep && (
          <p className="muted" role="status">
            等待输出…
          </p>
        )}
      {message.conflict_alert && (
        <div className="conflict-alert" role="alert">
          <AlertTriangle size={17} />
          <div>
            <strong>文件修改重叠提醒</strong>
            <p>{message.conflict_alert.message}</p>
            <ul>
              {message.conflict_alert.files.map((file) => (
                <li key={file}>
                  <code>{file}</code>
                </li>
              ))}
            </ul>
          </div>
          <Button onClick={onDiff}>查看差异</Button>
        </div>
      )}
      {message.git_diff_stat && (
        <details className="message-diff">
          <summary>
            <span className="message-diff-label">
              <FileDiff size={14} />
              <span>Git Diff 摘要</span>
            </span>
          </summary>
          <pre>{message.git_diff_stat}</pre>
        </details>
      )}
      {retryRoom &&
        agent &&
        original &&
        (message.status === "failed" || message.status === "cancelled") && (
          <Button
            variant="ghost"
            busy={retry.isPending}
            disabled={retry.isSuccess}
            onClick={() => retry.mutate()}
          >
            {retry.isSuccess
              ? "已重新提交"
              : "将原指令重发给 " + agent.display_name}
          </Button>
        )}
      {retry.isError && (
        <p role="alert" className="error-message">
          {formatErrorMessage(retry.error)}
        </p>
      )}
    </article>
  );
});
