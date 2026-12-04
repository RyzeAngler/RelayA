import { useState } from "react";
import { studioApi } from "../../api/studioApi";
import { useStudioMutation } from "../../api/studioQueries";
import { Button, Modal, QueryError } from "../../components/ui";
import type { StudioProject } from "../../types/studio";
import { ConsensusPanel } from "./ConsensusPanel";
export function ProjectSettingsDialog({
  project,
  onClose,
}: {
  project: StudioProject;
  onClose: () => void;
}) {
  const [name, setName] = useState(project.name);
  const [budget, setBudget] = useState(String(project.budget_limit_usd));
  const save = useStudioMutation(
    [["studio", "projects"]],
    () =>
      studioApi.updateProject(project.id, {
        name: name.trim(),
        budget_limit_usd: Number(budget) || 0,
      }),
    onClose,
  );
  return (
    <Modal open title="项目设置" onClose={onClose} busy={save.isPending}>
      <form
        className="studio-form"
        onSubmit={(event) => {
          event.preventDefault();
          save.mutate();
        }}
      >
        <label>
          项目名称
          <input
            autoFocus
            required
            value={name}
            onChange={(event) => setName(event.target.value)}
            maxLength={120}
          />
        </label>
        <label>
          项目目录
          <code className="executable-path inset">{project.root_path}</code>
        </label>
        <label>
          预算提醒（美元）
          <input
            type="number"
            min={0}
            step="0.01"
            value={budget}
            onChange={(event) => setBudget(event.target.value)}
            placeholder="0 表示不设置"
          />
        </label>
        {save.isError && (
          <QueryError error={save.error} retry={() => save.mutate()} />
        )}
        <footer className="dialog-actions">
          <Button onClick={onClose}>返回</Button>
          <Button
            type="submit"
            variant="primary"
            busy={save.isPending}
            disabled={!name.trim()}
          >
            保存项目
          </Button>
        </footer>
      </form>
      <details>
        <summary>项目共识</summary>
        <ConsensusPanel projectID={project.id} />
      </details>
    </Modal>
  );
}
