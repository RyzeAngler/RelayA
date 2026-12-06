import { SaveMessageMemory } from "./SharedMemory";
import { memo, useState } from "react";
import { displayMentions } from "./composerModel";
import { AgentIcon } from "./AgentIcon";
import type { Turn } from "../../types/studioRuns";
import { turnLabels } from "./runGraph";
import { MessageContent } from "./MessageContent";
import { TurnDeliveries } from "./TurnDeliveries";
import { AlertTriangle } from "lucide-react";
import { formatRelativeTime } from "../../lib/format";
import {
  type RoomAgent,
  type StudioRoom,
  type RoomMessage,
} from "../../types/studio";

export const MessageCard = memo(function MessageCard({
  message,
  turn,
  memoryRoom,
  agents,
}: {
  message: RoomMessage;
  turn?: Turn;
  memoryRoom?: StudioRoom;
  agents: RoomAgent[];
}) {
  const agent = agents.find((value) => value.id === message.sender_agent_id);
  const senderLabel =
    message.sender_kind === "user"
      ? "我"
      : (agent?.display_name ??
        (message.sender_kind === "agent" ? "已移出智能体" : "系统"));
  const isUser = message.sender_kind === "user";
  const [selectedFile, setSelectedFile] = useState("");
  const verifiedPaths = turn?.deliveries?.map((file) => file.path) ?? [];
  const reported =
    turn?.reported_files?.filter(
      (file) => !verifiedPaths.includes(file.path),
    ) ?? [];
  const filePaths = [
    ...verifiedPaths,
    ...reported.filter((file) => !file.error).map((file) => file.path),
  ];
  return (
    <>
      <article
        className={`msg studio-message${isUser ? " is-user" : ""}`}
        aria-label={isUser ? "我的消息" : `${senderLabel}的消息`}
      >
        <header className="msg-head">
          <span
            style={{
              display: "flex",
              alignItems: "center",
              gap: 7,
              fontWeight: 600,
            }}
          >
            {agent ? (
              <AgentIcon type={agent.agent_type} size={16} />
            ) : isUser ? (
              <span className="user-avatar-dot" aria-hidden="true" />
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
            style={{ fontSize: 12, color: "var(--text-muted)" }}
            dateTime={message.created_at}
            title={message.created_at}
          >
            {formatRelativeTime(message.created_at)}
          </time>
        </header>
        <div className="msg-body">
          <MessageContent
            openFile={setSelectedFile}
            filePaths={filePaths}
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
          {turn &&
            !message.content_markdown &&
            !message.body_unavailable &&
            turn.status !== "running" && (
              <p className="msg-turn-status" data-status={turn.status}>
                {turnLabels[turn.status]}
                {turn.error_text && " · " + turn.error_text}
              </p>
            )}
          {message.body_unavailable && (
            <p className="muted">此回复的正文已过期。</p>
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
        </div>
      </article>
      {turn && (verifiedPaths.length > 0 || reported.length > 0) && (
        <TurnDeliveries
          roomID={message.room_id}
          turn={turn}
          reported={reported}
          selected={selectedFile}
          select={setSelectedFile}
        />
      )}
    </>
  );
});
