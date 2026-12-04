import { useState } from "react";
import { ChevronDown, ChevronRight, Paperclip } from "lucide-react";
import { formatFileAvailability, formatFileSize } from "../../lib/format";
import type { TaskDetail } from "../../types/api";
import { agentPalette } from "../studio/AgentIcon";

export function TaskRequestDetails({
  detail,
  agentType,
}: {
  detail: TaskDetail;
  agentType?: string;
}) {
  const { payload } = detail;
  const [expanded, setExpanded] = useState(false);
  const hasDetails = Boolean(
    payload.expected_result ||
      payload.context_items.length ||
      payload.input_files.length,
  );
  return (
    <section className="card-25d hub-request">
      {agentType && (
        <div
          className="aura"
          style={{ background: agentPalette(agentType).color }}
        />
      )}
      {hasDetails ? (
        <button
          type="button"
          className="hub-request-toggle"
          aria-expanded={expanded}
          onClick={() => setExpanded(!expanded)}
        >
          任务请求详情
          {expanded ? <ChevronDown size={12} /> : <ChevronRight size={12} />}
        </button>
      ) : (
        <strong>任务请求详情</strong>
      )}
      {payload.description && (
        <div className="hub-description">{payload.description}</div>
      )}
      <div className="mono hub-parties">
        <span>发起方：{detail.sender.display_name}</span>
        <span>·</span>
        <span>接收方：{detail.recipient.display_name}</span>
      </div>
      {expanded && (
        <div className="hub-context">
          {payload.expected_result && (
            <section>
              <h3>期望结果</h3>
              <p>{payload.expected_result}</p>
            </section>
          )}
          {payload.context_items.map((item, index) => (
            <section key={`${item.kind}-${index}`}>
              <h3>{item.title || item.kind}</h3>
              {item.text && <p>{item.text}</p>}
              {item.uri && <code>{item.uri}</code>}
            </section>
          ))}
          {payload.input_files.map((file) => (
            <div className="hub-file" key={file.file_id}>
              <Paperclip size={15} />
              <span>{file.name}</span>
              <small>
                {file.availability === "ready"
                  ? formatFileSize(file.size_bytes)
                  : formatFileAvailability(file.availability)}
              </small>
            </div>
          ))}
        </div>
      )}
    </section>
  );
}
