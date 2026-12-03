import { ChevronDown, Paperclip } from "lucide-react";
import { Avatar, TaskBadge } from "../../components/ui";
import {
  formatFileAvailability,
  formatFileSize,
  formatRelativeTime,
  isTaskTerminal,
} from "../../lib/format";
import type { TaskDetail } from "../../types/api";
export function TaskRequestDetails({
  detail,
  localPersonID,
}: {
  detail: TaskDetail;
  localPersonID?: string;
}) {
  return (
    <>
      <div className="task-participants">
        <div
          className={`participant ${detail.sender.person_id === localPersonID ? "mine" : ""}`}
        >
          <Avatar
            name={detail.sender.display_name}
            src={detail.sender.avatar_url}
            size="small"
          />
          <strong>{detail.sender.display_name}</strong>
          <span className="muted">发起人</span>
          <span className="participant-end muted">
            {formatRelativeTime(detail.created_at)}
          </span>
        </div>
        <div
          className={`participant ${detail.recipient.person_id === localPersonID ? "mine" : ""}`}
        >
          <Avatar
            name={detail.recipient.display_name}
            src={detail.recipient.avatar_url}
            size="small"
          />
          <strong>
            {detail.recipient.person_id === localPersonID
              ? "我"
              : detail.recipient.display_name}
          </strong>
          <span className="muted">执行人</span>
          <span className="participant-end">
            <TaskBadge
              status={detail.status}
              cancelling={
                Boolean(detail.cancel_requested_at) &&
                !isTaskTerminal(detail.status)
              }
            />
          </span>
        </div>
      </div>
      {!!detail.payload.input_files.length && (
        <div className="file-chips">
          {detail.payload.input_files.map((file) => (
            <span className="file-chip" key={file.file_id}>
              <Paperclip size={16} />
              <span>{file.name}</span>
              <small>
                {file.availability === "ready"
                  ? formatFileSize(file.size_bytes)
                  : formatFileAvailability(file.availability)}
              </small>
            </span>
          ))}
        </div>
      )}
      {(detail.payload.description ||
        detail.payload.expected_result ||
        detail.payload.context_items.length > 0) && (
        <details className="task-context">
          <summary>
            任务详情
            <ChevronDown size={15} />
          </summary>
          <div>
            {detail.payload.description && (
              <section>
                <h3>任务说明</h3>
                <p className="text-content">{detail.payload.description}</p>
              </section>
            )}
            {detail.payload.expected_result && (
              <section>
                <h3>期望结果</h3>
                <p className="text-content">{detail.payload.expected_result}</p>
              </section>
            )}
            {detail.payload.context_items.map((item, index) => (
              <section key={`${item.kind}-${index}`}>
                <h3>{item.title || item.kind}</h3>
                {item.text && <p className="text-content">{item.text}</p>}
                {item.uri && <code className="wrap-text">{item.uri}</code>}
              </section>
            ))}
          </div>
        </details>
      )}
    </>
  );
}
