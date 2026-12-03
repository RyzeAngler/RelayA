import { useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Workflow } from "lucide-react";
import { formatErrorMessage } from "../../api/queries";
import { studioPlans, type OrchestrationSettings } from "../../api/studioPlans";
import { studioQueries, useStudioMutation } from "../../api/studioQueries";
import { Button, Loading, Modal, QueryError } from "../../components/ui";
import { planningAgentTypes, type RoomDetail } from "../../types/studio";

export function HostSettings({ detail }: { detail: RoomDetail }) {
  const [open, setOpen] = useState(false);
  const host = detail.agents?.find(
    (member) => member.id === detail.room.host_agent_id,
  );
  return (
    <>
      <button
        type="button"
        className="v3-nav-item"
        aria-label="设置主持人"
        onClick={() => setOpen(true)}
      >
        <Workflow size={14} />{" "}
        <span className="studio-action-label">
          {host ? `主持 · ${host.display_name}` : "分工设置"}
        </span>
      </button>
      {open && (
        <HostSettingsForm detail={detail} close={() => setOpen(false)} />
      )}
    </>
  );
}

function HostSettingsForm({
  detail,
  close,
}: {
  detail: RoomDetail;
  close: () => void;
}) {
  const { room, agents } = detail;
  const catalog = useQuery(studioQueries.catalog());
  const plannerTypes = planningAgentTypes(catalog.data?.agents);
  const [settings, setSettings] = useState<OrchestrationSettings>({
    host_agent_id: room.host_agent_id,
    always_use_host: room.always_use_host,
    max_handoff_hops: room.max_handoff_hops,
  });
  const client = useQueryClient();
  const save = useStudioMutation(
    () => studioPlans.settings(room.id, settings),
    (updated) => {
      client.setQueryData(
        studioQueries.room(room.id).queryKey,
        (prior) => prior && { ...prior, room: updated },
      );
      close();
    },
  );
  return (
    <Modal
      open
      busy={save.isPending}
      title="主持人设置"
      onClose={close}
      className="v3-config-drawer"
    >
      <label>
        分工不清时由谁主持
        <select
          value={settings.host_agent_id}
          onChange={(event) =>
            setSettings({
              ...settings,
              host_agent_id: event.target.value,
              always_use_host:
                Boolean(event.target.value) && settings.always_use_host,
            })
          }
        >
          <option value="">不设默认主持人</option>
          {(agents ?? [])
            .filter(
              (agent) =>
                plannerTypes.has(agent.agent_type) ||
                agent.id === room.host_agent_id,
            )
            .map((agent) => (
              <option
                key={agent.id}
                value={agent.id}
                disabled={!plannerTypes.has(agent.agent_type)}
              >
                {agent.display_name}
                {catalog.isSuccess && !plannerTypes.has(agent.agent_type)
                  ? "（当前不可用）"
                  : ""}
              </option>
            ))}
        </select>
      </label>
      {catalog.isPending && <Loading />}
      {catalog.isError && (
        <QueryError
          error={catalog.error}
          retry={() => void catalog.refetch()}
        />
      )}
      <label className="v3-inline-field">
        <input
          type="checkbox"
          disabled={!settings.host_agent_id}
          checked={settings.always_use_host}
          onChange={(event) =>
            setSettings({ ...settings, always_use_host: event.target.checked })
          }
        />
        所有任务都由主持人规划
      </label>
      <label>
        最多返工轮数
        <input
          type="number"
          min={0}
          step={1}
          value={
            Number.isNaN(settings.max_handoff_hops)
              ? ""
              : settings.max_handoff_hops
          }
          onChange={(event) =>
            setSettings({
              ...settings,
              max_handoff_hops: event.target.valueAsNumber,
            })
          }
        />
      </label>
      {save.isError && <p role="alert">{formatErrorMessage(save.error)}</p>}
      <footer className="dialog-actions">
        <Button
          busy={save.isPending}
          variant="primary"
          disabled={
            !Number.isInteger(settings.max_handoff_hops) ||
            settings.max_handoff_hops < 0
          }
          onClick={() => save.mutate()}
        >
          保存
        </Button>
      </footer>
    </Modal>
  );
}
