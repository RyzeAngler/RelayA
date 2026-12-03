import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ArrowRight,
  ChevronDown,
  FolderOpen,
  GitBranch,
  Info,
  Plus,
} from "lucide-react";
import { studioApi } from "../../api/studioApi";
import { studioQueries } from "../../api/studioQueries";
import { formatErrorMessage } from "../../api/queries";
import { Button, Loading, QueryError } from "../../components/ui";
import { useStudioWorkspace } from "../../state/studioWorkspace";
import {
  supportsStudio,
  planningAgentTypes,
  supportsNativeTUI,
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
  const [showTitle, setShowTitle] = useState(false);
  const [members, setMembers] = useState<RoomAgentInput[]>([]);
  // Undefined follows selection order; an empty string is the user's “no host” choice.
  const [preferredHost, setPreferredHost] = useState<string>();
  const [editHost, setEditHost] = useState(false);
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
  const hostType =
    members.length > 1 ? (preferredHost ?? planners[0]?.agent_type) : "";
  const host = planners.find((member) => member.agent_type === hostType);
  const registrations = candidates.filter(
    (entry) =>
      selectedTypes.has(entry.agent_type) &&
      (entry.capabilities?.project_register ?? entry.agent_type === "codex"),
  );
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
          room,
          ...(cached?.rooms ?? []).filter((item) => item.id !== room.id),
        ],
      }));
      const workspace = useStudioWorkspace.getState();
      workspace.selectProject(room.project_id);
      workspace.selectRoom(room.id, true);
      void client.invalidateQueries({ queryKey: ["studio"] });
    },
  });
  function removeMembers(types: string[]) {
    setMembers((previous) =>
      previous.filter((member) => !types.includes(member.agent_type)),
    );
    if (preferredHost && types.includes(preferredHost)) setPreferredHost("");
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
    <form
      className="v3-new-session"
      aria-label="新建会话"
      onSubmit={(event) => {
        event.preventDefault();
        if (canCreate) create.mutate();
      }}
    >
      <section className="new-session-section">
        <div className="new-session-heading">
          <label htmlFor="session-project">项目</label>
          {!showTitle && (
            <button
              type="button"
              className="session-text-action"
              disabled={create.isPending}
              onClick={() => setShowTitle(true)}
            >
              <Plus size={14} />
              添加会话名称
            </button>
          )}
        </div>
        {projects.length ? (
          <div className="session-project-picker">
            <FolderOpen size={17} aria-hidden="true" />
            <select
              id="session-project"
              value={projectID}
              disabled={create.isPending}
              onChange={(event) => setProjectID(event.target.value)}
            >
              {projects.map((project) => (
                <option key={project.id} value={project.id}>
                  {project.name}
                </option>
              ))}
            </select>
          </div>
        ) : (
          <Button onClick={openProject}>
            <FolderOpen size={15} />
            添加项目
          </Button>
        )}
        {showTitle && (
          <label className="session-title-field">
            会话名称
            <input
              autoFocus
              value={title}
              maxLength={100}
              disabled={create.isPending}
              placeholder="选填"
              onChange={(event) => setTitle(event.target.value)}
            />
          </label>
        )}
      </section>
      <section
        className="new-session-section"
        aria-labelledby="session-members"
      >
        <div className="new-session-heading">
          <h2 id="session-members">参与成员</h2>
          <span className="muted" aria-live="polite">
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
          <div className="v3-agent-options">
            {candidates.map((entry) => {
              const selected = selectedTypes.has(entry.agent_type);
              return (
                <label
                  key={entry.agent_type}
                  className="v3-agent-option"
                  data-selected={selected}
                >
                  <AgentIcon type={entry.agent_type} />
                  <span className="session-member-info">
                    <strong>{entry.display_name}</strong>
                    <small>
                      {[
                        entry.version,
                        entry.source && entry.source !== "builtin"
                          ? "外置插件"
                          : "",
                        supportsNativeTUI(entry) ? "原生终端" : "",
                      ]
                        .filter(Boolean)
                        .join(" · ")}
                    </small>
                  </span>
                  <input
                    type="checkbox"
                    checked={selected}
                    disabled={create.isPending}
                    aria-label={entry.display_name}
                    onChange={() => toggleMember(entry)}
                  />
                </label>
              );
            })}
          </div>
        ) : (
          <p role="status">未发现可参与会话的本机 Agent</p>
        )}
        {catalog.isSuccess && unavailable.length > 0 && (
          <div role="status">
            已选成员当前不可用：
            {unavailable.map((member) => member.display_name).join("、")}
            <Button
              disabled={create.isPending}
              onClick={() =>
                removeMembers(unavailable.map((member) => member.agent_type))
              }
            >
              移除不可用成员
            </Button>
          </div>
        )}
        {members.length > 1 && (
          <div className="session-host">
            <GitBranch size={15} aria-hidden="true" />
            {editHost ? (
              <select
                aria-label="默认主持人"
                autoFocus
                disabled={create.isPending}
                value={host?.agent_type ?? ""}
                onChange={(event) => {
                  setPreferredHost(event.target.value);
                  setEditHost(false);
                }}
              >
                <option value="">不设默认主持人</option>
                {planners.map((member) => (
                  <option key={member.agent_type} value={member.agent_type}>
                    {member.display_name}
                  </option>
                ))}
              </select>
            ) : (
              <span>
                {host ? (
                  <>
                    分工不清时由 <strong>{host.display_name}</strong> 主持
                  </>
                ) : planners.length ? (
                  "分工不清时再选主持人"
                ) : (
                  "当前成员仅支持直接指派"
                )}
              </span>
            )}
            {planners.length > 0 && (
              <button
                type="button"
                className="session-text-action"
                disabled={create.isPending}
                aria-expanded={editHost}
                onClick={() => setEditHost(!editHost)}
              >
                {editHost ? "收起" : "更改"}
                <ChevronDown size={12} />
              </button>
            )}
          </div>
        )}
      </section>
      {create.isError && (
        <p role="alert" className="error-message">
          {formatErrorMessage(create.error)}
        </p>
      )}
      <footer className="new-session-footer">
        {registrations.length > 0 && (
          <details className="session-trust">
            <summary>
              <Info size={13} />
              CLI 项目信任说明
            </summary>
            <p>
              创建时会将所选项目路径登记到{" "}
              {registrations.map((entry) => entry.display_name).join("、")}{" "}
              的本机项目信任配置中。
            </p>
          </details>
        )}
        <Button
          type="submit"
          busy={create.isPending}
          disabled={!canCreate}
          variant="primary"
        >
          创建会话
          <ArrowRight size={15} />
        </Button>
      </footer>
    </form>
  );
}
