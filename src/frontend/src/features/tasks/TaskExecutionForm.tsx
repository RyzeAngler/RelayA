import { ArrowRight, ChevronDown } from "lucide-react";
import { useQuery } from "@tanstack/react-query";
import { studioQueries } from "../../api/studioQueries";
import { Button } from "../../components/ui";
import { DirectoryPickerField } from "../../components/PathPickerFields";
import type { EligibleAgent } from "../../types/api";

export function TaskExecutionForm({
  mustAccept,
  directory,
  agentId,
  agents,
  selectedAgent,
  isActionPending,
  hasUnavailableFiles,
  onDirectoryChange,
  onAgentChange,
  onExecute,
}: {
  mustAccept: boolean;
  directory: string;
  agentId: string;
  agents: EligibleAgent[];
  selectedAgent?: EligibleAgent;
  isActionPending: boolean;
  hasUnavailableFiles: boolean;
  onDirectoryChange: (directory: string) => void;
  onAgentChange: (agentId: string) => void;
  onExecute: () => void;
}) {
  const projects = useQuery(studioQueries.projects());
  return (
    <footer className="task-footer execution-controls">
      <div className="execution-fields">
        <DirectoryPickerField
          label="本机项目目录"
          value={directory}
          onChange={onDirectoryChange}
          disabled={isActionPending}
        />
        <div className="select-shell inset">
          <select
            aria-label="已打开项目"
            value={
              projects.data?.projects.some(
                (item) => item.root_path === directory,
              )
                ? directory
                : ""
            }
            disabled={isActionPending}
            onChange={(event) => onDirectoryChange(event.target.value)}
          >
            <option value="" disabled>
              {projects.isError ? "无法读取已打开项目" : "从已打开项目中选择"}
            </option>
            {projects.data?.projects.map((project) => (
              <option key={project.id} value={project.root_path}>
                {project.name}
              </option>
            ))}
          </select>
          <ChevronDown size={15} />
        </div>
        <div className="select-shell inset">
          <select
            aria-label="执行智能体"
            value={agentId}
            disabled={isActionPending}
            onChange={(event) => onAgentChange(event.target.value)}
          >
            <option value="" disabled>
              选择智能体
            </option>
            {agentId && !selectedAgent && (
              <option value={agentId} disabled>
                智能体已不可用
              </option>
            )}
            {agents.map((agent) => (
              <option
                key={agent.agent_id}
                value={agent.agent_id}
                disabled={!agent.selectable}
              >
                {agent.display_name}
                {!agent.selectable
                  ? ` · ${agent.unavailable_reason || "不可用"}`
                  : ""}
              </option>
            ))}
          </select>
          <ChevronDown size={15} />
        </div>
      </div>
      <Button
        variant="primary"
        busy={isActionPending}
        disabled={
          !directory.trim() || !selectedAgent?.selectable || hasUnavailableFiles
        }
        onClick={onExecute}
      >
        {mustAccept ? "接受并执行" : "执行任务"}
        <ArrowRight size={19} />
      </Button>
    </footer>
  );
}
