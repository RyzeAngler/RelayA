import { ArrowRight, ChevronDown, FolderOpen } from "lucide-react";
import { desktopApi } from "../../api/desktopApi";
import { Button, IconButton } from "../../components/ui";
import type { EligibleAgent } from "../../types/api";

export function TaskExecutionForm({
  directory,
  agentId,
  agents,
  selectedAgent,
  isActionPending,
  isPickerPending,
  hasUnavailableFiles,
  onDirectoryChange,
  onAgentChange,
  onPickDirectory,
  onExecute,
}: {
  directory: string;
  agentId: string;
  agents: EligibleAgent[];
  selectedAgent?: EligibleAgent;
  isActionPending: boolean;
  isPickerPending: boolean;
  hasUnavailableFiles: boolean;
  onDirectoryChange: (directory: string) => void;
  onAgentChange: (agentId: string) => void;
  onPickDirectory: () => void;
  onExecute: () => void;
}) {
  return (
    <footer className="task-footer execution-controls">
      <div className="execution-fields">
        <div className="directory-control inset">
          <FolderOpen size={17} />
          <input
            aria-label="本机项目目录"
            value={directory}
            placeholder="本机项目目录"
            onChange={(event) => onDirectoryChange(event.target.value)}
            disabled={isActionPending || isPickerPending}
          />
          {desktopApi.hasDirectoryPicker && (
            <IconButton
              className="flat"
              label="选择项目目录"
              onClick={onPickDirectory}
              disabled={isActionPending || isPickerPending}
            >
              <FolderOpen size={16} />
            </IconButton>
          )}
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
          !directory.trim() ||
          !selectedAgent?.selectable ||
          isPickerPending ||
          hasUnavailableFiles
        }
        onClick={onExecute}
      >
        执行任务
        <ArrowRight size={19} />
      </Button>
    </footer>
  );
}
