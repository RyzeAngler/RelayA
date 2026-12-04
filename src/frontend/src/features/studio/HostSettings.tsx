import { useQuery, useQueryClient } from "@tanstack/react-query";
import { AgentIcon } from "./AgentIcon";
import { formatErrorMessage } from "../../api/queries";
import { studioPlans } from "../../api/studioPlans";
import { studioQueries, useStudioMutation } from "../../api/studioQueries";
import { Button } from "../../components/ui";
import { planningAgentTypes, type RoomDetail } from "../../types/studio";

export function HostSettings({ detail }: { detail: RoomDetail }) {
  const { room, agents } = detail;
  const catalog = useQuery(studioQueries.catalog());
  const plannerTypes = planningAgentTypes(catalog.data?.agents);
  const host = agents.find((agent) => agent.id === room.host_agent_id);
  const available = agents.filter(
    (agent) =>
      plannerTypes.has(agent.agent_type) || agent.id === room.host_agent_id,
  );
  const client = useQueryClient();
  const change = useStudioMutation(
    [["studio", "rooms", room.project_id]],
    (id: string) =>
      studioPlans.settings(room.id, {
        host_agent_id: id,
        ...(!id && { always_use_host: false }),
      }),
    (updated) =>
      client.setQueryData(
        studioQueries.room(room.id).queryKey,
        (prior) => prior && { ...prior, room: updated },
      ),
  );
  return (
    <>
      <label className="host-pill has-tip tip-bottom" data-tip="切换主持人">
        {host ? (
          <AgentIcon type={host.agent_type} size={13} />
        ) : (
          <span className="dot" style={{ background: "var(--text-muted)" }} />
        )}
        <select
          aria-label="设置主持人"
          value={room.host_agent_id || ""}
          disabled={change.isPending || catalog.isPending || catalog.isError}
          onChange={(event) => change.mutate(event.target.value)}
        >
          <option value="">没有主持</option>
          {available.map((agent) => (
            <option
              key={agent.id}
              value={agent.id}
              disabled={!plannerTypes.has(agent.agent_type)}
            >
              {agent.display_name}
            </option>
          ))}
        </select>
      </label>
      {catalog.isError && (
        <Button
          className="compact"
          title={formatErrorMessage(catalog.error)}
          onClick={() => void catalog.refetch()}
        >
          重试
        </Button>
      )}
      {change.isError && (
        <span role="alert" className="error-message">
          {formatErrorMessage(change.error)}
        </span>
      )}
    </>
  );
}
