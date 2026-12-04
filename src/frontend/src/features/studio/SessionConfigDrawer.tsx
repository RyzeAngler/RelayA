import { SharedMemory } from "./SharedMemory";
import { fileSession } from "../../api/studioMemory";
import { useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { formatErrorMessage } from "../../api/queries";
import { studioApi } from "../../api/studioApi";
import { studioQueries, useStudioMutation } from "../../api/studioQueries";
import { QueryError } from "../../components/ui";
import {
  supportsStudio,
  type RoomAgent,
  type RoomAgentSettings,
  type RoomDetail,
} from "../../types/studio";
import { AgentIcon } from "./AgentIcon";
import { AgentModelControls } from "./AgentModelControls";
import { WorkspaceDialog } from "./WorkspaceDialog";

export function SessionConfigDrawer({
  detail,
  close,
}: {
  detail: RoomDetail;
  close: () => void;
}) {
  const catalog = useQuery(studioQueries.catalog());
  const candidates = catalog.data?.agents.filter(supportsStudio) ?? [];
  const available = candidates.filter(
    (item) =>
      item.available &&
      !detail.agents.some((agent) => agent.agent_type === item.agent_type),
  );
  const [provider, setProvider] = useState("");
  const selected =
    available.find((item) => item.agent_type === provider) ?? available[0];
  const add = useStudioMutation(
    [
      ["studio", "room", detail.room.id],
      ["studio", "rooms", detail.room.project_id],
    ],
    studioApi.addAgent.bind(null, detail.room.id),
    () => setProvider(""),
  );
  return (
    <WorkspaceDialog
      title="会话配置"
      drawer
      className="studio-config-drawer"
      onClose={close}
    >
      <div id="configBody">
        {fileSession(detail.room.active_session_id) && (
          <SharedMemory
            key={detail.room.active_session_id}
            room={detail.room}
          />
        )}
        {detail.agents.map((agent) => (
          <MemberSettings
            key={agent.id}
            projectID={detail.room.project_id}
            agent={agent}
            canRemove={detail.agents.length > 1}
            available={candidates.some(
              (item) => item.agent_type === agent.agent_type && item.available,
            )}
          />
        ))}
        <div className="config-add-member">
          <select
            className="select"
            id="cfgAddSel"
            aria-label="添加成员"
            value={selected?.agent_type ?? ""}
            onChange={(event) => setProvider(event.target.value)}
          >
            {!available.length && (
              <option value="">
                {catalog.isSuccess ? "全部成员已加入" : ""}
              </option>
            )}
            {available.map((item) => (
              <option value={item.agent_type} key={item.agent_type}>
                {item.display_name}
              </option>
            ))}
          </select>
          <button
            type="button"
            className="btn-primary"
            id="btnCfgAdd"
            disabled={!selected || add.isPending}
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
          </button>
        </div>
        {catalog.isError && (
          <QueryError
            error={catalog.error}
            retry={() => void catalog.refetch()}
          />
        )}
        {add.isError && <p role="alert">{formatErrorMessage(add.error)}</p>}
      </div>
    </WorkspaceDialog>
  );
}

function MemberSettings({
  agent,
  projectID,
  available,
  canRemove,
}: {
  agent: RoomAgent;
  projectID: string;
  available: boolean;
  canRemove: boolean;
}) {
  const client = useQueryClient();
  const save = useStudioMutation(
    [],
    studioApi.patchRoomAgent.bind(null, agent.id),
    (updated) => {
      client.setQueryData(
        studioQueries.room(agent.room_id).queryKey,
        (detail) =>
          detail && {
            ...detail,
            agents: detail.agents.map((member) =>
              member.id === updated.id ? updated : member,
            ),
          },
      );
    },
  );
  const remove = useStudioMutation(
    [
      ["studio", "room", agent.room_id],
      ["studio", "rooms", projectID],
    ],
    () => studioApi.removeAgent(agent.room_id, agent.id),
  );
  const busy =
    ["running", "stopping", "tui_attached"].includes(agent.turn_status) ||
    remove.isPending ||
    save.isPending;
  const settings: RoomAgentSettings = {
    model_name: agent.model_name,
    reasoning_effort: agent.reasoning_effort ?? "",
    fast_mode: agent.fast_mode ?? false,
  };
  return (
    <section
      className="card-25d member-settings-card"
      aria-label={agent.display_name}
    >
      <div className="member-settings-head">
        <strong>
          <AgentIcon type={agent.agent_type} size={18} />
          {agent.display_name}
        </strong>
        <button
          type="button"
          className="chip-btn"
          disabled={!canRemove || busy}
          onClick={() => remove.mutate()}
        >
          移除
        </button>
      </div>
      {available ? (
        <AgentModelControls
          provider={agent.agent_type}
          value={settings}
          change={save.mutate}
          disabled={busy}
        />
      ) : (
        <span className="muted">{agent.model_name}</span>
      )}
      {(save.isError || remove.isError) && (
        <p role="alert">{formatErrorMessage(save.error ?? remove.error)}</p>
      )}
    </section>
  );
}
