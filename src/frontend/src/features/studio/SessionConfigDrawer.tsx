import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { studioApi } from "../../api/studioApi";
import { studioQueries, useStudioMutation } from "../../api/studioQueries";
import { formatErrorMessage } from "../../api/queries";
import { Button, CopyButton, Modal } from "../../components/ui";
import type {
  RoomAgent,
  RoomAgentSettings,
  RoomDetail,
  StudioAgentType,
} from "../../types/studio";
import { supportsStudio } from "../../types/studio";
import { AgentModelControls } from "./AgentModelControls";

export function SessionConfigDrawer({
  detail,
  close,
}: {
  detail: RoomDetail;
  close: () => void;
}) {
  const [confirmSession, setConfirmSession] = useState(false);
  const reset = useStudioMutation(
    () => studioApi.newRoomSession(detail.room),
    close,
  );
  const sources = useQuery(studioQueries.catalog());
  const [provider, setProvider] = useState<StudioAgentType | "">("");
  const add = useStudioMutation(
    studioApi.addAgent.bind(null, detail.room.id),
    () => setProvider(""),
  );
  const candidates = sources.data?.agents.filter(supportsStudio);
  const selected = candidates?.find(
    (item) => item.agent_type === provider && item.available,
  );
  return (
    <Modal open title="会话配置" onClose={close} className="v3-config-drawer">
      <section>
        <h3>聊天会话</h3>
        {confirmSession ? (
          <>
            <p>
              开始新聊天将切换当前对话和工作目录，各成员会开启新的原生会话。
            </p>
            <Button busy={reset.isPending} onClick={() => reset.mutate()}>
              确认开始新聊天
            </Button>
            <Button
              disabled={reset.isPending}
              onClick={() => setConfirmSession(false)}
            >
              返回
            </Button>
          </>
        ) : (
          <Button onClick={() => setConfirmSession(true)}>开始新聊天</Button>
        )}
        {reset.isError && <p role="alert">{formatErrorMessage(reset.error)}</p>}
      </section>
      <h3>成员</h3>
      {detail.agents.map((agent) => (
        <MemberSettings
          key={agent.id}
          agent={agent}
          available={candidates?.some(
            (entry) => entry.agent_type === agent.agent_type && entry.available,
          )}
        />
      ))}
      <div className="v3-config-add">
        <select
          aria-label="添加成员"
          value={provider}
          onChange={(event) => {
            setProvider(
              candidates?.find((item) => item.agent_type === event.target.value)
                ?.agent_type ?? "",
            );
          }}
        >
          <option value="">选择智能体</option>
          {candidates
            ?.filter(
              (item) =>
                item.available &&
                !detail.agents.some(
                  (agent) => agent.agent_type === item.agent_type,
                ),
            )
            .map((item) => (
              <option key={item.agent_type} value={item.agent_type}>
                {item.source && item.source !== "builtin"
                  ? `${item.display_name}（外置插件）`
                  : item.display_name}
              </option>
            ))}
        </select>
        <Button
          className="compact"
          busy={add.isPending}
          disabled={!selected}
          onClick={() => {
            if (selected)
              add.mutate({
                agent_type: selected.agent_type,
                display_name: selected.display_name,
                model_name: "",
              });
          }}
        >
          添加成员
        </Button>
      </div>
      {sources.isError && (
        <div role="alert">
          {formatErrorMessage(sources.error)}{" "}
          <button type="button" onClick={() => void sources.refetch()}>
            重试
          </button>
        </div>
      )}
      {add.isError && <p role="alert">{formatErrorMessage(add.error)}</p>}
    </Modal>
  );
}

function MemberSettings({
  agent,
  available,
}: {
  agent: RoomAgent;
  available?: boolean;
}) {
  const [draft, setDraft] = useState<RoomAgentSettings>({
    model_name: agent.model_name,
    reasoning_effort: agent.reasoning_effort ?? "",
    fast_mode: agent.fast_mode ?? false,
  });
  const save = useStudioMutation(
    studioApi.patchRoomAgent.bind(null, agent.id),
    (updated) =>
      setDraft({
        model_name: updated.model_name,
        reasoning_effort: updated.reasoning_effort ?? "",
        fast_mode: updated.fast_mode ?? false,
      }),
  );
  const remove = useStudioMutation(() =>
    studioApi.removeAgent(agent.room_id, agent.id),
  );
  const [confirm, setConfirm] = useState(false);
  const busy = ["running", "stopping", "tui_attached"].includes(
    agent.turn_status,
  );
  const dirty =
    draft.model_name !== agent.model_name ||
    draft.reasoning_effort !== (agent.reasoning_effort ?? "") ||
    draft.fast_mode !== (agent.fast_mode ?? false);
  return (
    <section
      className="surface v3-agent-option"
      aria-label={agent.display_name}
    >
      <h3>{agent.display_name}</h3>
      {available === false && (
        <p role="status">该成员当前不可用。历史会话已保留。</p>
      )}
      {available && (
        <AgentModelControls
          provider={agent.agent_type}
          value={draft}
          change={setDraft}
          disabled={busy || save.isPending}
        />
      )}
      <div className="v3-session-id">
        <span>Session ID</span>
        {agent.provider_session_id ? (
          <>
            <code>{agent.provider_session_id}</code>
            <CopyButton
              value={agent.provider_session_id}
              label="复制 Session ID"
            />
          </>
        ) : (
          <span className="muted">尚未建立</span>
        )}
      </div>
      <div className="button-row">
        <Button
          className="compact"
          disabled={
            busy ||
            !available ||
            !dirty ||
            Boolean(draft.model_name && !draft.model_name.trim())
          }
          busy={save.isPending}
          onClick={() => save.mutate(draft)}
        >
          保存配置
        </Button>
        <Button
          className="compact"
          variant={confirm ? "danger" : "ghost"}
          disabled={busy}
          busy={remove.isPending}
          onClick={() => (confirm ? remove.mutate() : setConfirm(true))}
        >
          {confirm ? "确认移除" : "移除成员"}
        </Button>
        {confirm && (
          <Button
            className="compact"
            variant="ghost"
            onClick={() => setConfirm(false)}
          >
            取消
          </Button>
        )}
      </div>
      {(save.isError || remove.isError) && (
        <p role="alert">{formatErrorMessage(save.error ?? remove.error)}</p>
      )}
    </section>
  );
}
