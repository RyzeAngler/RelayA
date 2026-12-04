import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { studioApi } from "../../api/studioApi";
import { studioQueries } from "../../api/studioQueries";
import { formatErrorMessage } from "../../api/queries";
import { Loading, QueryError } from "../../components/ui";
import { useStudioWorkspace } from "../../state/studioWorkspace";
import {
  supportsStudio,
  planningAgentTypes,
  type AgentCatalogEntry,
  type RoomAgentInput,
  type StudioProject,
} from "../../types/studio";
import { AgentIcon } from "./AgentIcon";
import "./new-session.css";

export function NewSessionPage({
  projects,
  initial,
  openProject,
}: {
  projects: StudioProject[];
  initial: string;
  openProject: () => void;
}) {
  const [projectID, setProjectID] = useState(initial || projects[0]?.id || "");
  const [title, setTitle] = useState("");
  const [members, setMembers] = useState<RoomAgentInput[]>([]);
  const catalog = useQuery(studioQueries.catalog());
  const candidates = catalog.data?.agents.filter(supportsStudio) ?? [];
  const availableTypes = new Set(candidates.map((entry) => entry.agent_type));
  const unavailable = members.filter(
    (member) => !availableTypes.has(member.agent_type),
  );
  const selectedTypes = new Set(members.map((member) => member.agent_type));
  const plannerTypes = planningAgentTypes(candidates);
  const planners = members.filter((member) =>
    plannerTypes.has(member.agent_type),
  );
  const host = members.length > 1 ? planners[0] : undefined;
  const currentRoom = useStudioWorkspace((state) => state.roomID);
  const client = useQueryClient();
  const create = useMutation({
    mutationFn: () =>
      studioApi.createRoom(projectID, {
        title: title.trim(),
        agents: members,
        ...(host && { host_agent_type: host.agent_type }),
      }),
    onSuccess: async (room) => {
      const rooms = studioQueries.rooms(room.project_id);
      await client.cancelQueries({ queryKey: rooms.queryKey });
      client.setQueryData(rooms.queryKey, (cached) => ({
        rooms: [
          {
            ...room,
            member_agent_types: members.map((member) => member.agent_type),
          },
          ...(cached?.rooms ?? []).filter((item) => item.id !== room.id),
        ],
      }));
      const workspace = useStudioWorkspace.getState();
      workspace.selectProject(room.project_id);
      workspace.selectRoom(room.id, true);
      void client.invalidateQueries({ queryKey: rooms.queryKey });
    },
  });
  function removeMembers(types: string[]) {
    setMembers((previous) =>
      previous.filter((member) => !types.includes(member.agent_type)),
    );
  }
  function toggleMember(entry: AgentCatalogEntry) {
    if (selectedTypes.has(entry.agent_type)) removeMembers([entry.agent_type]);
    else
      setMembers((previous) => [
        ...previous,
        {
          agent_type: entry.agent_type,
          display_name: entry.display_name,
          model_name: "",
        },
      ]);
  }
  const canCreate =
    projects.some((project) => project.id === projectID) &&
    members.length > 0 &&
    catalog.isSuccess &&
    !unavailable.length &&
    !create.isPending;
  return (
    <div className="page-scroll v3-new-session">
      <form
        className="page-full"
        style={{ maxWidth: 740 }}
        onSubmit={(event) => {
          event.preventDefault();
          if (canCreate) create.mutate();
        }}
      >
        <div
          style={{
            display: "flex",
            justifyContent: "space-between",
            alignItems: "center",
          }}
        >
          <span style={{ fontWeight: 600, fontSize: 14 }}>新建协作会话</span>
          {currentRoom && (
            <button
              type="button"
              className="chip-btn"
              onClick={() =>
                useStudioWorkspace.getState().selectRoom(currentRoom)
              }
            >
              返回当前会话
            </button>
          )}
        </div>
        <div className="card-25d">
          <div className="ns-grid">
            <div className="ns-field">
              <label htmlFor="nsProj">本地项目</label>
              <select
                className="select"
                id="nsProj"
                value={projectID}
                disabled={create.isPending}
                onChange={(e) => setProjectID(e.target.value)}
              >
                {projects.map((project) => (
                  <option key={project.id} value={project.id}>
                    {project.name} — {project.root_path}
                  </option>
                ))}
              </select>
            </div>
            <div className="ns-field">
              <label htmlFor="nsTitle">会话标题（可选）</label>
              <input
                type="text"
                className="input"
                id="nsTitle"
                value={title}
                disabled={create.isPending}
                onChange={(e) => setTitle(e.target.value)}
                placeholder="留空按首条任务自动命名"
              />
            </div>
          </div>
          {!projects.length && (
            <button type="button" className="chip-btn" onClick={openProject}>
              添加项目
            </button>
          )}
        </div>
        <div className="card-25d">
          <div style={{ display: "flex", justifyContent: "space-between" }}>
            <strong>选择参与智能体</strong>
            <span
              style={{ fontSize: 11, color: "var(--text-muted)" }}
              aria-live="polite"
            >
              已选 {members.length} 位
            </span>
          </div>
          {catalog.isError ? (
            <QueryError
              error={catalog.error}
              retry={() => void catalog.refetch()}
            />
          ) : catalog.isPending ? (
            <Loading />
          ) : candidates.length ? (
            <div className="ns-grid">
              {candidates.map((entry) => (
                <button
                  className={`member-row-pick ${selectedTypes.has(entry.agent_type) ? "picked" : ""}`}
                  type="button"
                  key={entry.agent_type}
                  aria-pressed={selectedTypes.has(entry.agent_type)}
                  disabled={create.isPending}
                  onClick={() => toggleMember(entry)}
                >
                  <span
                    style={{ display: "flex", alignItems: "center", gap: 9 }}
                  >
                    <AgentIcon type={entry.agent_type} size={22} />
                    <span>
                      <strong>{entry.display_name}</strong>
                      <span
                        className="mono"
                        style={{
                          display: "block",
                          fontSize: 10.5,
                          color: "var(--text-muted)",
                        }}
                      >
                        {entry.version}
                      </span>
                    </span>
                  </span>
                  <strong aria-hidden>
                    {selectedTypes.has(entry.agent_type) ? "✓" : "+"}
                  </strong>
                </button>
              ))}
            </div>
          ) : (
            <p role="status">未发现可参与会话的本机智能体</p>
          )}
          {unavailable.length > 0 && (
            <button
              type="button"
              className="chip-btn"
              onClick={() =>
                removeMembers(unavailable.map((member) => member.agent_type))
              }
            >
              移除不可用成员
            </button>
          )}
          {create.isError && (
            <p role="alert">{formatErrorMessage(create.error)}</p>
          )}
          <div
            style={{
              display: "flex",
              justifyContent: "flex-end",
              marginTop: 4,
            }}
          >
            <button
              type="submit"
              className="btn-primary"
              id="btnNsCreate"
              disabled={!canCreate}
            >
              创建会话 →
            </button>
          </div>
        </div>
      </form>
    </div>
  );
}
