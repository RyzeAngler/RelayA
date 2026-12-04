import { useState } from "react";
import { Trash2 } from "lucide-react";
import { studioApi } from "../../api/studioApi";
import { useStudioMutation } from "../../api/studioQueries";
import {
  Button,
  Confirm,
  CopyButton,
  EmptyState,
  QueryError,
} from "../../components/ui";
import type { RoomAgent } from "../../types/studio";
export function AgentContext({
  roomID,
  agents,
  selectedID,
  onSelect,
}: {
  roomID: string;
  agents: RoomAgent[];
  selectedID: string;
  onSelect: (id: string) => void;
}) {
  const agent = agents.find((value) => value.id === selectedID) ?? agents[0];
  const [newSession, setNewSession] = useState(false);
  const [removing, setRemoving] = useState(false);
  const rollover = useStudioMutation(
    [["studio", "room", roomID]],
    (id: string) => studioApi.rolloverAgent(roomID, id),
    () => setNewSession(false),
  );
  const remove = useStudioMutation(
    [
      ["studio", "room", roomID],
      ["studio", "rooms"],
    ],
    (id: string) => studioApi.removeAgent(roomID, id),
    () => {
      setRemoving(false);
      onSelect("");
    },
  );
  const stop = useStudioMutation(
    [
      ["studio", "room", roomID],
      ["studio", "messages", roomID],
    ],
    (id: string) => studioApi.stopAgent(roomID, id),
  );
  if (!agent) return <EmptyState title="选择协作智能体" />;
  const running =
    agent.turn_status === "running" || agent.turn_status === "stopping";
  const exact =
    agent.context_occupancy_status === "exact" &&
    agent.context_limit_tokens > 0;
  const resume =
    agent.agent_type === "codex"
      ? `codex resume ${agent.provider_session_id}`
      : agent.agent_type === "antigravity"
        ? `agy --conversation ${agent.provider_session_id}`
        : "";
  return (
    <>
      <div className="context-scroll">
        <label className="context-agent-select">
          智能体
          <select
            value={agent.id}
            onChange={(event) => onSelect(event.target.value)}
          >
            {agents.map((value) => (
              <option key={value.id} value={value.id}>
                {value.display_name}
              </option>
            ))}
          </select>
        </label>
        <section className="context-section">
          <h3>上下文占用</h3>
          <strong>
            {exact
              ? `${Math.round((agent.last_context_tokens / agent.context_limit_tokens) * 100)}%`
              : "上下文占用未知"}
          </strong>
          {exact && (
            <>
              <progress
                max={agent.context_limit_tokens}
                value={agent.last_context_tokens}
                aria-label="上下文占用"
              />
              <p className="muted">
                {agent.last_context_tokens.toLocaleString()} /{" "}
                {agent.context_limit_tokens.toLocaleString()} tokens
              </p>
            </>
          )}
        </section>
        <section className="context-section">
          <h3>原生 Session ID</h3>
          <code className="session-id">
            {agent.provider_session_id || "首次回复后绑定"}
          </code>
          {agent.provider_session_id && (
            <>
              <CopyButton
                value={agent.provider_session_id}
                label="复制 Session ID"
              />
              {resume && <CopyButton value={resume} label="复制恢复命令" />}
            </>
          )}
          <p className="muted">
            {agent.native_storage_hint || "会话将保存在智能体的原生目录"}
          </p>
        </section>
        {(agent.active_pid > 0 || agent.last_error) && (
          <section className="context-section">
            <h3>执行信息</h3>
            {agent.active_pid > 0 && (
              <p className="muted">PID {agent.active_pid}</p>
            )}
            {agent.last_error && (
              <p className="error-message">{agent.last_error}</p>
            )}
          </section>
        )}
        {rollover.isError && (
          <QueryError
            error={rollover.error}
            retry={() => rollover.mutate(agent.id)}
          />
        )}
        <Button
          variant="ghost"
          onClick={() => {
            remove.reset();
            setRemoving(true);
          }}
          disabled={running}
        >
          <Trash2 size={13} />
          移出聊天室
        </Button>
      </div>
      {stop.isError && (
        <QueryError error={stop.error} retry={() => stop.mutate(agent.id)} />
      )}
      {running ? (
        <Button
          variant="danger"
          onClick={() => stop.mutate(agent.id)}
          busy={stop.isPending}
        >
          停止生成
        </Button>
      ) : (
        <Button
          onClick={() => {
            rollover.reset();
            setNewSession(true);
          }}
          disabled={!agent.provider_session_id}
        >
          开启新会话
        </Button>
      )}
      <Confirm
        open={newSession}
        title="开启新会话？"
        description="将总结当前讨论并切换到新的原生会话。若总结失败，将保留当前会话。"
        confirmLabel="总结并开启新会话"
        busy={rollover.isPending}
        error={rollover.error}
        onClose={() => {
          rollover.reset();
          setNewSession(false);
        }}
        onConfirm={() => rollover.mutate(agent.id)}
      />
      <Confirm
        open={removing}
        title="移出智能体？"
        description={`将从聊天室移除 ${agent.display_name}。原生会话记录会保留。`}
        confirmLabel="移出智能体"
        danger
        busy={remove.isPending}
        error={remove.error}
        onClose={() => {
          remove.reset();
          setRemoving(false);
        }}
        onConfirm={() => remove.mutate(agent.id)}
      />
    </>
  );
}
