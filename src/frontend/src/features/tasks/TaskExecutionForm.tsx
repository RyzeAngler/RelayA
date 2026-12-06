import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { studioQueries } from "../../api/studioQueries";
import { AgentIcon } from "../studio/AgentIcon";
import { getDesktopBridge } from "../../lib/desktopBridge";
import type { EligibleAgent } from "../../types/api";

export function TaskExecutionForm({
  directory,
  agentId,
  agents,
  isActionPending,
  onDirectoryChange,
  onAgentChange,
}: {
  directory: string;
  agentId: string;
  agents: EligibleAgent[];
  isActionPending: boolean;
  onDirectoryChange: (directory: string) => void;
  onAgentChange: (agentId: string) => void;
}) {
  const projects = useQuery(studioQueries.projects());
  const [choosing, setChoosing] = useState(false);
  const [error, setError] = useState("");
  const selectDirectory = getDesktopBridge()?.selectDirectory;
  const registered = projects.data?.projects ?? [];
  async function chooseProject(value: string) {
    setError("");
    if (value !== "@pick-directory") {
      onDirectoryChange(value);
      return;
    }
    if (!selectDirectory) return;
    setChoosing(true);
    try {
      const path = await selectDirectory({
        title: "选择本机项目目录",
        defaultPath: directory || undefined,
      });
      if (path) onDirectoryChange(path);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "无法打开系统选择器");
    } finally {
      setChoosing(false);
    }
  }
  return (
    <div className="hub-exec-grid">
      <div className="hub-exec-col">
        <label className="hub-field">
          <span>1. 选择本地执行项目</span>
          <select
            className="select"
            aria-label="已打开项目"
            value={directory}
            disabled={isActionPending || choosing}
            onChange={(event) => void chooseProject(event.target.value)}
          >
            <option value="" disabled>
              选择本地项目
            </option>
            {registered.map((project) => (
              <option key={project.id} value={project.root_path}>
                {project.name} — {project.root_path}
              </option>
            ))}
            {directory &&
              !registered.some(
                (project) => project.root_path === directory,
              ) && <option value={directory}>{directory}</option>}
            {selectDirectory && (
              <option value="@pick-directory">选择其他目录…</option>
            )}
          </select>
        </label>
        {(error || projects.isError) && (
          <small role="alert">{error || "无法读取已打开项目"}</small>
        )}
      </div>
      <fieldset className="hub-agent-field" disabled={isActionPending}>
        <legend>
          <span>2. 选择执行的智能体</span>
        </legend>
        <div className="accept-agent-pills">
          {agents.map((agent) => (
            <button
              key={agent.agent_id}
              data-agent-id={agent.agent_id}
              type="button"
              disabled={!agent.selectable}
              aria-pressed={agentId === agent.agent_id}
              title={agent.unavailable_reason ?? undefined}
              className={`accept-agent-pill ${agentId === agent.agent_id ? "picked" : ""}`}
              onClick={() => onAgentChange(agent.agent_id)}
            >
              <AgentIcon type={agent.agent_type} size={16} />
              <span>{agent.display_name}</span>
            </button>
          ))}
          {!agents.length && (
            <span className="hub-meta">当前没有可执行此任务的智能体</span>
          )}
        </div>
      </fieldset>
    </div>
  );
}
