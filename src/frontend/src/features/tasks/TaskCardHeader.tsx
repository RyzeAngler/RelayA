import { Menu } from "@base-ui/react/menu";
import {
  ChevronDown,
  ChevronUp,
  FileCode2,
  MoreHorizontal,
  Network,
} from "lucide-react";
import { toast } from "sonner";
import { Avatar, IconButton, TaskBadge } from "../../components/ui";
import {
  copyText,
  formatDate,
  formatRelativeTime,
  formatShortId,
} from "../../lib/format";
import type { TaskStatus, TaskSummary } from "../../types/api";

export function TaskCardHeader({
  task,
  status,
  description,
  expanded,
  isCancelling,
  onToggle,
  onNetwork,
}: {
  task: TaskSummary;
  status: TaskStatus;
  description?: string;
  expanded: boolean;
  isCancelling: boolean;
  onToggle: () => void;
  onNetwork: () => void;
}) {
  return (
    <header className="task-card-header">
      <button
        className="task-heading"
        type="button"
        onClick={onToggle}
        aria-expanded={expanded}
        aria-controls={`task-body-${task.task_id}`}
      >
        <span className="task-icon">
          <FileCode2 strokeWidth={1.65} />
        </span>
        <span className="task-heading-text">
          {expanded && (
            <span className="eyebrow">{formatShortId(task.task_id)}</span>
          )}
          <span className="task-title">{task.title || "未命名任务"}</span>
          {expanded && (
            <span className="task-subtitle">
              {description || formatDate(task.created_at)}
            </span>
          )}
        </span>
      </button>
      {!expanded && (
        <>
          <div className="avatar-stack">
            <Avatar
              name={task.sender.display_name}
              src={task.sender.avatar_url}
              size="small"
            />
            {task.sender.person_id !== task.recipient.person_id && (
              <Avatar
                name={task.recipient.display_name}
                src={task.recipient.avatar_url}
                size="small"
              />
            )}
          </div>
          <time className="task-time" dateTime={task.updated_at}>
            {formatRelativeTime(task.updated_at)}
          </time>
          <TaskBadge status={status} cancelling={isCancelling} />
        </>
      )}
      <div className="task-tools">
        {expanded && (
          <>
            <IconButton label="查看协作关系" onClick={onNetwork}>
              <Network />
            </IconButton>
            <Menu.Root>
              <Menu.Trigger className="icon-button" aria-label="更多任务操作">
                <MoreHorizontal />
              </Menu.Trigger>
              <Menu.Portal>
                <Menu.Positioner sideOffset={8} align="end">
                  <Menu.Popup className="menu">
                    <Menu.Item
                      className="menu-item"
                      onClick={() => {
                        void copyText(task.task_id)
                          .then(() => toast.success("任务 ID 已复制"))
                          .catch(() => toast.error("复制失败"));
                      }}
                    >
                      复制任务 ID
                    </Menu.Item>
                  </Menu.Popup>
                </Menu.Positioner>
              </Menu.Portal>
            </Menu.Root>
          </>
        )}
        <IconButton
          label={expanded ? "收起任务" : "展开任务"}
          onClick={onToggle}
          aria-expanded={expanded}
          aria-controls={`task-body-${task.task_id}`}
        >
          {expanded ? <ChevronUp /> : <ChevronDown />}
        </IconButton>
      </div>
    </header>
  );
}
