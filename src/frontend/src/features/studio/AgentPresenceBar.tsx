import { AgentIcon } from "./AgentIcon";
import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Plus, Square } from "lucide-react";
import { studioApi } from "../../api/studioApi";
import { studioQueries, useStudioMutation } from "../../api/studioQueries";
import { Badge, Button, Loading, Modal, QueryError } from "../../components/ui";
import type { RoomAgent, StudioAgentType } from "../../types/studio";
import { supportsStudio } from "../../types/studio";

export function AgentPresenceBar({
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
  const [adding, setAdding] = useState(false);
  const stop = useStudioMutation(
    [
      ["studio", "room", roomID],
      ["studio", "messages", roomID],
    ],
    () => studioApi.cancelRoom(roomID),
  );
  const active = agents.some((agent) =>
    ["running", "stopping"].includes(agent.turn_status),
  );
  return (
    <>
      <div className="presence-bar surface">
        <div className="agent-capsules">
          {agents.map((agent) => (
            <button
              type="button"
              key={agent.id}
              className={`agent-capsule ${selectedID === agent.id ? "selected" : ""}`}
              onClick={() => onSelect(agent.id)}
              aria-pressed={selectedID === agent.id}
            >
              <span className="agent-cap-top">
                <AgentIcon type={agent.agent_type} size={16} />
                <strong>{agent.display_name}</strong>
                <span
                  className={`status-dot ${agent.turn_status === "running" ? "violet" : agent.turn_status === "error" ? "red" : "green"}`}
                />
              </span>
              <span className="cap-meta">
                {agent.context_occupancy_status === "exact" &&
                agent.context_limit_tokens > 0
                  ? `${Math.round((agent.last_context_tokens / agent.context_limit_tokens) * 100)}% 上下文`
                  : "上下文占用未知"}
              </span>
              <Badge
                tone={
                  agent.turn_status === "running"
                    ? "violet"
                    : agent.turn_status === "error"
                      ? "red"
                      : "neutral"
                }
              >
                {agent.turn_status === "running"
                  ? "回复中"
                  : agent.turn_status === "stopping"
                    ? "正在停止"
                    : agent.turn_status === "error"
                      ? "调用失败"
                      : "就绪"}
              </Badge>
            </button>
          ))}
          <Button
            onClick={() => setAdding(true)}
            variant="ghost"
            disabled={!roomID}
          >
            <Plus size={15} />
            添加智能体
          </Button>
        </div>
        {active && (
          <Button
            variant="danger"
            busy={stop.isPending}
            onClick={() => stop.mutate()}
          >
            <Square size={13} />
            停止生成
          </Button>
        )}
      </div>
      {stop.isError && (
        <QueryError error={stop.error} retry={() => stop.mutate()} />
      )}
      {adding && (
        <AddRoomAgent roomID={roomID} onClose={() => setAdding(false)} />
      )}
    </>
  );
}
function AddRoomAgent({
  roomID,
  onClose,
}: {
  roomID: string;
  onClose: () => void;
}) {
  const catalog = useQuery(studioQueries.catalog());
  const [type, setType] = useState<StudioAgentType | "">("");
  const [model, setModel] = useState("");
  const entry = catalog.data?.agents.find((agent) => agent.agent_type === type);
  const create = useStudioMutation(
    [
      ["studio", "room", roomID],
      ["studio", "rooms"],
    ],
    () => {
      if (!type || !entry) throw new Error("请选择本机 Agent");
      return studioApi.addAgent(roomID, {
        agent_type: type,
        display_name: entry.display_name,
        model_name: model.trim(),
      });
    },
    onClose,
  );
  return (
    <Modal
      open
      title="添加协作智能体"
      onClose={onClose}
      busy={create.isPending}
    >
      <form
        className="studio-form"
        onSubmit={(event) => {
          event.preventDefault();
          create.mutate();
        }}
      >
        <label>
          智能体
          <select
            value={type}
            onChange={(event) => setType(event.target.value as StudioAgentType)}
          >
            {<option value="">选择智能体</option>}
            {catalog.data?.agents
              .filter(supportsStudio)
              .map(({ agent_type, display_name }) => (
                <option key={agent_type} value={agent_type}>
                  {display_name}
                </option>
              ))}
          </select>
        </label>
        <label>
          模型
          <input
            value={model}
            onChange={(event) => setModel(event.target.value)}
            placeholder="使用原生默认模型"
          />
        </label>
        {catalog.isPending && <Loading label="正在探测本机智能体…" />}
        {entry && !entry.available && (
          <p className="error-message">{entry.install_hint}</p>
        )}
        {catalog.isError && (
          <QueryError
            error={catalog.error}
            retry={() => void catalog.refetch()}
          />
        )}
        {create.isError && (
          <QueryError error={create.error} retry={() => create.mutate()} />
        )}
        <footer className="dialog-actions">
          <Button onClick={onClose}>返回</Button>
          <Button
            type="submit"
            variant="primary"
            disabled={!entry?.available}
            busy={create.isPending}
          >
            添加智能体
          </Button>
        </footer>
      </form>
    </Modal>
  );
}
