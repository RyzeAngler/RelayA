import { SaveMessageMemory } from "./SharedMemory";
import { memo } from "react";
import { displayMentions, encodeMention } from "./composerModel";
import { AgentIcon } from "./AgentIcon";
import { MessageContent } from "./MessageContent";
import { useStudioMutation } from "../../api/studioQueries";
import { formatErrorMessage } from "../../api/queries";
import { submitPlanDraft } from "./submitPlanDraft";
import { AlertTriangle } from "lucide-react";
import { Button } from "../../components/ui";
import { formatRelativeTime } from "../../lib/format";
import {
  type RoomAgent,
  type StudioRoom,
  type RoomMessage,
} from "../../types/studio";

export const MessageCard = memo(function MessageCard({
  message,
  original,
  retryRoom,
  memoryRoom,
  agents,
}: {
  message: RoomMessage;
  original?: RoomMessage;
  retryRoom?: StudioRoom;
  memoryRoom?: StudioRoom;
  agents: RoomAgent[];
}) {
  const agent = agents.find((value) => value.id === message.sender_agent_id);
  const retry = useStudioMutation(
    [
      ["studio", "plans", message.room_id],
      ["studio", "messages", message.room_id],
    ],
    () => {
      if (!original || !agent || !retryRoom)
        throw new Error("找不到原指令或接收成员");
      return submitPlanDraft(
        retryRoom,
        encodeMention(agent) + " " + original.content_markdown,
      );
    },
  );
  const senderLabel =
    message.sender_kind === "user"
      ? "我"
      : (agent?.display_name ??
        (message.sender_kind === "agent" ? "已移出智能体" : "系统"));
  return (
    <article
      className="msg studio-message"
      aria-label={
        message.sender_kind === "user" ? "我的消息" : `${senderLabel}的消息`
      }
    >
      <header className="msg-head">
        <span
          style={{
            display: "flex",
            alignItems: "center",
            gap: 6,
            fontWeight: 600,
          }}
        >
          {agent ? (
            <AgentIcon type={agent.agent_type} size={16} />
          ) : (
            <span
              className="dot"
              style={{ background: "var(--text-primary)" }}
            />
          )}
          {senderLabel}
        </span>
        <time
          className="mono"
          style={{ fontSize: 10.5, color: "var(--text-muted)" }}
          dateTime={message.created_at}
          title={message.created_at}
        >
          {formatRelativeTime(message.created_at)}
        </time>
      </header>
      <div className="msg-body">
        <MessageContent
          content={
            message.sender_kind === "user"
              ? displayMentions(message.content_markdown)
              : message.content_markdown
          }
        />
        {memoryRoom &&
          agent &&
          message.status === "completed" &&
          message.content_markdown && (
            <SaveMessageMemory room={memoryRoom} message={message} />
          )}
        {message.body_unavailable && (
          <p className="muted">
            会话正文仅在运行时展示。已交付的文件可在协作画布中打开。
          </p>
        )}
        {message.status === "streaming" && !message.content_markdown && (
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
          </div>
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
      </div>
    </article>
  );
});
