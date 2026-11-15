import { useState, type CSSProperties } from "react";
import { Collapsible } from "@base-ui/react/collapsible";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ArrowRight,
  Check,
  ChevronDown,
  ChevronUp,
  Download,
  FileCode2,
  FileText,
  FolderOpen,
  MoreHorizontal,
  Network,
  Paperclip,
  X,
} from "lucide-react";
import { Menu } from "@base-ui/react/menu";
import { toast } from "sonner";
import { desktopApi } from "../../api/desktopApi";
import { queries } from "../../api/queries";
import {
  Avatar,
  Badge,
  Button,
  Confirm,
  CopyButton,
  IconButton,
  Loading,
  QueryError,
  TaskBadge,
} from "../../components/ui";
import {
  copyText,
  fileAvailability,
  fileSize,
  formatDate,
  isTerminal,
  relativeTime,
  shortId,
  taskLabels,
} from "../../lib/format";
import { useWorkspace } from "../../state/workspace";
import type { TaskDetail, TaskOutcome, TaskSummary } from "../../types/api";
import { getOutcomePresentation } from "../../app/outcomePresentation";

export function TaskCard({
  task,
  expanded,
  index,
  onToggle,
  onNetwork,
}: {
  task: TaskSummary;
  expanded: boolean;
  index: number;
  onToggle: () => void;
  onNetwork: () => void;
}) {
  const detail = useQuery({ ...queries.task(task.task_id), enabled: expanded });
  const current =
    detail.data && detail.data.revision >= task.revision ? detail.data : task;
  const cancelling =
    "cancel_requested_at" in current &&
    Boolean(current.cancel_requested_at) &&
    !isTerminal(current.status);
  return (
    <Collapsible.Root
      open={expanded}
      className={`task-card surface task-${current.status} ${expanded ? "expanded" : ""}`}
      style={
        { "--entry-delay": `${Math.min(index, 4) * 50}ms` } as CSSProperties
      }
    >
      {expanded && (
        <span className="folio-tab">
          {cancelling ? "取消中" : taskLabels[current.status]}
        </span>
      )}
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
              <span className="eyebrow">{shortId(task.task_id)}</span>
            )}
            <span className="task-title">{task.title || "未命名任务"}</span>
            {expanded && (
              <span className="task-subtitle">
                {detail.data?.payload.description ||
                  formatDate(task.created_at)}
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
              {relativeTime(task.updated_at)}
            </time>
            <TaskBadge status={current.status} cancelling={cancelling} />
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
      <Collapsible.Panel
        className="task-panel"
        id={`task-body-${task.task_id}`}
      >
        <div className="task-body">
          {detail.isPending ? (
            <Loading />
          ) : detail.data ? (
            <>
              <TaskContent detail={detail.data} />
              {detail.isError && (
                <QueryError
                  error={detail.error}
                  retry={() => void detail.refetch()}
                />
              )}
            </>
          ) : (
            <QueryError
              error={detail.error}
              retry={() => void detail.refetch()}
            />
          )}
        </div>
      </Collapsible.Panel>
    </Collapsible.Root>
  );
}

type TaskAction = "accept" | "reject" | "execute" | "cancel";
function TaskContent({ detail }: { detail: TaskDetail }) {
  const client = useQueryClient();
  const node = useQuery(queries.node());
  const settings = useQuery(queries.settings());
  const draft = useWorkspace((state) => state.drafts[detail.task_id]);
  const setDraft = useWorkspace((state) => state.setDraft);
  const [confirm, setConfirm] = useState<"reject" | "cancel" | null>(null);
  const agents = detail.eligible_agents ?? [];
  const defaultAgent =
    agents.find(
      (agent) =>
        agent.agent_id === settings.data?.default_agent_id && agent.selectable,
    ) ?? agents.find((agent) => agent.selectable);
  const agentId = draft?.agentId || defaultAgent?.agent_id || "";
  const directory = draft?.directory ?? "";
  const selectedAgent = agents.find((agent) => agent.agent_id === agentId);
  const canExecute =
    detail.permissions.can_execute &&
    detail.status === "accepted" &&
    !detail.cancel_requested_at;
  const canCancel =
    node.data?.person.person_id === detail.sender.person_id &&
    !isTerminal(detail.status) &&
    !detail.cancel_requested_at;
  const action = useMutation({
    mutationFn: (kind: TaskAction) => {
      if (kind === "cancel") return desktopApi.cancelTask(detail.task_id);
      if (kind === "execute")
        return desktopApi.startTask(
          detail.task_id,
          agentId,
          directory.trim(),
          detail.revision,
        );
      return desktopApi.decideTask(
        detail.task_id,
        { status: kind === "accept" ? "accepted" : "rejected" },
        detail.revision,
      );
    },
    onSuccess: (result, kind) => {
      client.setQueryData(queries.task(detail.task_id).queryKey, result);
      void client.invalidateQueries({ queryKey: ["tasks"] });
      void client.invalidateQueries({ queryKey: ["agents"] });
      setConfirm(null);
      toast.success(
        {
          accept: "任务已接受",
          reject: "任务已拒绝",
          execute: "任务已提交执行",
          cancel: result.status === "cancelled" ? "任务已取消" : "已请求取消",
        }[kind],
      );
    },
    onError: () => {
      void client.invalidateQueries({
        queryKey: queries.task(detail.task_id).queryKey,
      });
    },
  });
  const picker = useMutation({
    mutationFn: desktopApi.selectProjectDirectory,
    onSuccess: (directory) => {
      if (directory) setDraft(detail.task_id, { directory });
    },
  });
  return (
    <>
      <div className="task-participants">
        <div
          className={`participant ${detail.sender.person_id === node.data?.person.person_id ? "mine" : ""}`}
        >
          <Avatar
            name={detail.sender.display_name}
            src={detail.sender.avatar_url}
            size="small"
          />
          <strong>{detail.sender.display_name}</strong>
          <span className="muted">发起人</span>
          <span className="participant-end muted">
            {relativeTime(detail.created_at)}
          </span>
        </div>
        <div
          className={`participant ${detail.recipient.person_id === node.data?.person.person_id ? "mine" : ""}`}
        >
          <Avatar
            name={detail.recipient.display_name}
            src={detail.recipient.avatar_url}
            size="small"
          />
          <strong>
            {detail.recipient.person_id === node.data?.person.person_id
              ? "我"
              : detail.recipient.display_name}
          </strong>
          <span className="muted">执行人</span>
          <span className="participant-end">
            <TaskBadge
              status={detail.status}
              cancelling={
                Boolean(detail.cancel_requested_at) &&
                !isTerminal(detail.status)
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
                  ? fileSize(file.size_bytes)
                  : fileAvailability(file.availability)}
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
      {detail.cancel_requested_at && !isTerminal(detail.status) && (
        <p className="inline-notice">
          <Badge tone="amber">取消中</Badge>等待执行端确认停止
        </p>
      )}
      {detail.outcome && <Outcome outcome={detail.outcome} />}
      {(detail.permissions.can_accept || detail.permissions.can_reject) &&
        detail.status === "pending_acceptance" && (
          <footer className="task-footer">
            <span className="muted">{detail.recipient.display_name}</span>
            <div className="button-row">
              {detail.permissions.can_reject && (
                <Button
                  variant="ghost"
                  disabled={action.isPending}
                  onClick={() => setConfirm("reject")}
                >
                  拒绝
                </Button>
              )}
              {detail.permissions.can_accept && (
                <Button
                  variant="primary"
                  busy={action.isPending}
                  onClick={() => action.mutate("accept")}
                >
                  <Check size={17} />
                  接受任务
                </Button>
              )}
            </div>
          </footer>
        )}
      {canExecute && (
        <footer className="task-footer execution-controls">
          <div className="execution-fields">
            <div className="directory-control inset">
              <FolderOpen size={17} />
              <input
                aria-label="本机项目目录"
                value={directory}
                placeholder="本机项目目录"
                onChange={(event) =>
                  setDraft(detail.task_id, { directory: event.target.value })
                }
                disabled={action.isPending || picker.isPending}
              />
              {desktopApi.hasDirectoryPicker && (
                <IconButton
                  className="flat"
                  label="选择项目目录"
                  onClick={() => picker.mutate()}
                  disabled={action.isPending || picker.isPending}
                >
                  <FolderOpen size={16} />
                </IconButton>
              )}
            </div>
            <div className="select-shell inset">
              <select
                aria-label="执行智能体"
                value={agentId}
                disabled={action.isPending}
                onChange={(event) =>
                  setDraft(detail.task_id, { agentId: event.target.value })
                }
              >
                <option value="" disabled>
                  选择智能体
                </option>
                {agentId && !selectedAgent && (
                  <option value={agentId} disabled>
                    智能体已不可用
                  </option>
                )}
                {agents.map((agent) => (
                  <option
                    key={agent.agent_id}
                    value={agent.agent_id}
                    disabled={!agent.selectable}
                  >
                    {agent.display_name}
                    {!agent.selectable
                      ? ` · ${agent.unavailable_reason || "不可用"}`
                      : ""}
                  </option>
                ))}
              </select>
              <ChevronDown size={15} />
            </div>
          </div>
          <Button
            variant="primary"
            busy={action.isPending}
            disabled={
              !directory.trim() ||
              !selectedAgent?.selectable ||
              picker.isPending ||
              detail.payload.input_files.some(
                (file) => file.availability !== "ready",
              )
            }
            onClick={() => action.mutate("execute")}
          >
            执行任务
            <ArrowRight size={19} />
          </Button>
        </footer>
      )}
      {canCancel && (
        <div className="task-secondary-actions">
          <Button
            variant="ghost"
            className="danger-text compact"
            disabled={action.isPending}
            onClick={() => setConfirm("cancel")}
          >
            <X size={15} />
            取消任务
          </Button>
        </div>
      )}
      <Confirm
        open={confirm !== null}
        title={confirm === "cancel" ? "取消这个任务？" : "拒绝这个任务？"}
        description={
          confirm === "cancel"
            ? "将向执行端请求停止，已经生成的结果仍会保留。"
            : "发起人会收到拒绝状态。"
        }
        confirmLabel={confirm === "cancel" ? "请求取消" : "拒绝任务"}
        danger
        onClose={() => setConfirm(null)}
        busy={action.isPending}
        onConfirm={() => {
          if (confirm) action.mutate(confirm);
        }}
      />
    </>
  );
}

function Outcome({ outcome }: { outcome: TaskOutcome }) {
  const presentation = getOutcomePresentation(outcome);
  return (
    <section className="outcome">
      <header>
        <h3>执行结果</h3>
        {outcome.summary && (
          <CopyButton value={outcome.summary} label="复制结果" />
        )}
      </header>
      {presentation.kind === "failure" ? (
        <div className="result-failure" role="alert">
          <strong>{presentation.heading}</strong>
          <p className="text-content">{presentation.message}</p>
        </div>
      ) : presentation.kind === "summary" ? (
        <p className="text-content">{presentation.heading}</p>
      ) : (
        <p className="muted">{presentation.heading}</p>
      )}
      {outcome.items?.map((item) => (
        <details className="result-item" key={item.id}>
          <summary>
            <FileText size={16} />
            {item.title || item.kind}
            <ChevronDown size={14} />
          </summary>
          <pre>{item.content}</pre>
        </details>
      ))}
      {outcome.artifacts?.map((artifact) => (
        <Artifact key={artifact.artifact_id} artifact={artifact} />
      ))}
    </section>
  );
}
function Artifact({
  artifact,
}: {
  artifact: NonNullable<TaskOutcome["artifacts"]>[number];
}) {
  const download = useMutation({
    mutationFn: () =>
      desktopApi.downloadArtifact(artifact.artifact_id, artifact.name),
    onSuccess: () => toast.success("文件已开始下载"),
  });
  return (
    <div className="artifact">
      <span className="file-icon">
        <FileText size={20} />
      </span>
      <span className="artifact-name">
        <strong>{artifact.name}</strong>
        <small>
          {fileSize(artifact.size_bytes)} ·{" "}
          {fileAvailability(artifact.availability)}
        </small>
      </span>
      {artifact.availability === "ready" && (
        <Button
          className="compact"
          busy={download.isPending}
          onClick={() => download.mutate()}
        >
          <Download size={16} />
          下载
        </Button>
      )}
    </div>
  );
}
