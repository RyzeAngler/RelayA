import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { toast } from "sonner";
import { desktopApi } from "../../api/desktopApi";
import { queries } from "../../api/queries";
import {
  CopyButton,
  TaskBadge,
  Confirm,
  Loading,
  QueryError,
} from "../../components/ui";
import { formatRelativeTime, isTaskTerminal } from "../../lib/format";
import { useWorkspace } from "../../state/workspace";
import type { TaskDetail, TaskSummary } from "../../types/api";
import { TaskExecutionForm } from "./TaskExecutionForm";
import { TaskRequestDetails } from "./TaskRequestDetails";
import { TaskOutcomeSection } from "./TaskOutcome";
import { AgentIcon } from "../studio/AgentIcon";

export function TaskCard({
  task,
  onNetwork,
}: {
  task: TaskSummary;
  onNetwork: () => void;
}) {
  const detail = useQuery(queries.task(task.task_id));
  const current =
    detail.data && detail.data.revision >= task.revision ? detail.data : task;
  return (
    <section className="hub-detail" aria-label="任务详情">
      <header className="hub-detail-heading">
        <div>
          <div className="hub-meta mono">
            <span title="复制任务 ID">
              <CopyButton value={task.task_id} label={task.task_id} />
            </span>{" "}
            · {formatRelativeTime(current.updated_at)}
          </div>
          <h2>
            {"payload" in current ? current.payload.title : current.title}
          </h2>
        </div>
        <button
          type="button"
          className="btn-secondary"
          aria-label="查看协作关系"
          onClick={onNetwork}
        >
          协作图谱 ↗
        </button>
      </header>
      {detail.isPending && <Loading />}
      {detail.isError && (
        <QueryError error={detail.error} retry={() => void detail.refetch()} />
      )}
      {detail.data && <TaskContent detail={detail.data} />}
    </section>
  );
}
type TaskAction = "accept-and-execute" | "reject" | "execute" | "cancel";

function TaskContent({ detail }: { detail: TaskDetail }) {
  const client = useQueryClient();
  const node = useQuery(queries.node());
  const settings = useQuery(queries.settings());
  const inventory = useQuery(queries.agents());
  const draft = useWorkspace((state) => state.drafts[detail.task_id]);
  const setDraft = useWorkspace((state) => state.setDraft);
  const [pendingConfirm, setPendingConfirm] = useState<
    "reject" | "cancel" | null
  >(null);
  const agents = detail.eligible_agents ?? [];
  const defaultAgent = agents.find(
    (agent) =>
      agent.agent_id === settings.data?.default_agent_id && agent.selectable,
  );
  const agentId = draft?.agentId || defaultAgent?.agent_id || "";
  const directory = draft?.directory ?? "";
  const selectedAgent = agents.find((agent) => agent.agent_id === agentId);
  const mustAccept = detail.status === "pending_acceptance";
  const canExecute =
    (mustAccept
      ? detail.permissions.can_accept
      : detail.permissions.can_execute && detail.status === "accepted") &&
    !detail.cancel_requested_at;
  const canCancel =
    node.data?.person.person_id === detail.sender.person_id &&
    !isTaskTerminal(detail.status) &&
    !detail.cancel_requested_at;
  const action = useMutation({
    mutationFn: (kind: TaskAction) => {
      if (kind === "cancel") return desktopApi.cancelTask(detail.task_id);
      if (kind === "execute" || kind === "accept-and-execute") {
        const execute =
          kind === "execute"
            ? desktopApi.startTask
            : desktopApi.acceptAndExecuteTask;
        return execute(
          detail.task_id,
          agentId,
          directory.trim(),
          detail.revision,
        );
      }
      return desktopApi.decideTask(
        detail.task_id,
        { status: "rejected" },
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
          "accept-and-execute": "任务已接受并提交执行",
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
  const assignedAgent = (inventory.data?.items ?? agents).find(
    (agent) => agent.agent_id === detail.assigned_agent_id,
  );
  const canReject = detail.permissions.can_reject && mustAccept;
  return (
    <>
      <TaskRequestDetails
        detail={detail}
        agentType={assignedAgent?.agent_type}
      />
      <section className="card-25d hub-execution">
        <strong>
          {canExecute
            ? mustAccept
              ? "接收并配置独立执行（不新建本机协作会话）"
              : "配置独立执行"
            : "执行状态与结果"}
        </strong>
        {canExecute && (
          <TaskExecutionForm
            directory={directory}
            agentId={agentId}
            agents={agents}
            isActionPending={action.isPending}
            onDirectoryChange={(directory) =>
              setDraft(detail.task_id, { directory })
            }
            onAgentChange={(agentId) => setDraft(detail.task_id, { agentId })}
          />
        )}
        {!canExecute && (
          <div className="hub-state">
            {assignedAgent && (
              <AgentIcon type={assignedAgent.agent_type} size={18} />
            )}
            <TaskBadge
              status={detail.status}
              cancelling={
                Boolean(detail.cancel_requested_at) &&
                !isTaskTerminal(detail.status)
              }
            />
          </div>
        )}
        {detail.outcome && <TaskOutcomeSection outcome={detail.outcome} />}
        {(canExecute || canReject || canCancel) && (
          <div className="hub-action-row">
            {canExecute && (
              <button
                type="button"
                className="btn-primary"
                disabled={
                  action.isPending ||
                  !directory.trim() ||
                  !selectedAgent?.selectable ||
                  detail.payload.input_files.some(
                    (file) => file.availability !== "ready",
                  )
                }
                onClick={() =>
                  action.mutate(mustAccept ? "accept-and-execute" : "execute")
                }
              >
                {mustAccept ? "接受并独立执行" : "执行任务"}
              </button>
            )}
            {canReject && (
              <button
                type="button"
                className="btn-danger"
                disabled={action.isPending}
                onClick={() => setPendingConfirm("reject")}
              >
                拒绝任务
              </button>
            )}
            {canCancel && (
              <button
                type="button"
                className="btn-secondary"
                disabled={action.isPending}
                onClick={() => setPendingConfirm("cancel")}
              >
                取消任务
              </button>
            )}
          </div>
        )}
      </section>
      <Confirm
        open={pendingConfirm !== null}
        title={
          pendingConfirm === "cancel" ? "取消这个任务？" : "拒绝这个任务？"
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
