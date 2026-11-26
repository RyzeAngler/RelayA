import { useState, type CSSProperties } from "react";
import { Collapsible } from "@base-ui/react/collapsible";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Check, ChevronDown, Paperclip, X } from "lucide-react";
import { toast } from "sonner";
import { desktopApi } from "../../api/desktopApi";
import { queries } from "../../api/queries";
import {
  Avatar,
  Badge,
  Button,
  Confirm,
  Loading,
  QueryError,
  TaskBadge,
} from "../../components/ui";
import {
  formatFileAvailability,
  formatFileSize,
  formatRelativeTime,
  isTaskTerminal,
  taskLabels,
} from "../../lib/format";
import { useWorkspace } from "../../state/workspace";
import type { TaskDetail, TaskSummary } from "../../types/api";
import { TaskCardHeader } from "./TaskCardHeader";
import { TaskExecutionForm } from "./TaskExecutionForm";
import { TaskOutcomeSection } from "./TaskOutcome";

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
  const isCancelling =
    "cancel_requested_at" in current &&
    Boolean(current.cancel_requested_at) &&
    !isTaskTerminal(current.status);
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
          {isCancelling ? "取消中" : taskLabels[current.status]}
        </span>
      )}
      <TaskCardHeader
        task={task}
        status={current.status}
        description={detail.data?.payload.description}
        expanded={expanded}
        isCancelling={isCancelling}
        onToggle={onToggle}
        onNetwork={onNetwork}
      />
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
  const [pendingConfirm, setPendingConfirm] = useState<
    "reject" | "cancel" | null
  >(null);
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
    !isTaskTerminal(detail.status) &&
    !detail.cancel_requested_at;
  const action = useMutation({
    mutationFn: (kind: TaskAction) => {
      if (kind === "cancel") return desktopApi.cancelTask(detail.task_id);
      if (kind === "execute") {
        return desktopApi.startTask(
          detail.task_id,
          agentId,
          directory.trim(),
          detail.revision,
        );
      }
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
      setPendingConfirm(null);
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
    onSuccess: (selectedDirectory) => {
      if (selectedDirectory) {
        setDraft(detail.task_id, { directory: selectedDirectory });
      }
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
            {formatRelativeTime(detail.created_at)}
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
      {detail.cancel_requested_at && !isTaskTerminal(detail.status) && (
        <p className="inline-notice">
          <Badge tone="amber">取消中</Badge>等待执行端确认停止
        </p>
      )}
      {detail.outcome && <TaskOutcomeSection outcome={detail.outcome} />}
      {(detail.permissions.can_accept || detail.permissions.can_reject) &&
        detail.status === "pending_acceptance" && (
          <footer className="task-footer">
            <span className="muted">{detail.recipient.display_name}</span>
            <div className="button-row">
              {detail.permissions.can_reject && (
                <Button
                  variant="ghost"
                  disabled={action.isPending}
                  onClick={() => setPendingConfirm("reject")}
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
        <TaskExecutionForm
          directory={directory}
          agentId={agentId}
          agents={agents}
          selectedAgent={selectedAgent}
          isActionPending={action.isPending}
          isPickerPending={picker.isPending}
          hasUnavailableFiles={detail.payload.input_files.some(
            (file) => file.availability !== "ready",
          )}
          onDirectoryChange={(nextDir) =>
            setDraft(detail.task_id, { directory: nextDir })
          }
          onAgentChange={(nextAgentId) =>
            setDraft(detail.task_id, { agentId: nextAgentId })
          }
          onPickDirectory={() => picker.mutate()}
          onExecute={() => action.mutate("execute")}
        />
      )}
      {canCancel && (
        <div className="task-secondary-actions">
          <Button
            variant="ghost"
            className="danger-text compact"
            disabled={action.isPending}
            onClick={() => setPendingConfirm("cancel")}
          >
            <X size={15} />
            取消任务
          </Button>
        </div>
      )}
      <Confirm
        open={pendingConfirm !== null}
        title={
          pendingConfirm === "cancel" ? "取消这个任务？" : "拒绝这个任务？"
        }
        description={
          pendingConfirm === "cancel"
            ? "将向执行端请求停止，已经生成的结果仍会保留。"
            : "发起人会收到拒绝状态。"
        }
        confirmLabel={pendingConfirm === "cancel" ? "请求取消" : "拒绝任务"}
        danger
        onClose={() => setPendingConfirm(null)}
        busy={action.isPending}
        onConfirm={() => {
          if (pendingConfirm) action.mutate(pendingConfirm);
        }}
      />
    </>
  );
}
