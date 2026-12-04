import { useState } from "react";
import { studioApi } from "../../api/studioApi";
import { useStudioMutation } from "../../api/studioQueries";
import { QueryError } from "../../components/ui";
import { getDesktopBridge } from "../../lib/desktopBridge";
import { useMutation } from "@tanstack/react-query";
import { WorkspaceDialog } from "./WorkspaceDialog";
import type { StudioProject } from "../../types/studio";

export function LoadProjectDialog({
  onClose,
  onCreated,
}: {
  onClose: () => void;
  onCreated: (project: StudioProject) => void;
}) {
  const [name, setName] = useState("");
  const [directory, setDirectory] = useState("");
  const create = useStudioMutation(
    [["studio", "projects"]],
    studioApi.createProject,
    (project) => {
      onCreated(project);
      onClose();
    },
  );
  const selectDirectory = getDesktopBridge()?.selectDirectory;
  const picker = useMutation({
    mutationFn: async () => selectDirectory?.({ title: "选择项目目录" }),
    onSuccess: (value) => {
      if (value) {
        setDirectory(value);
        setName(
          (previous) =>
            previous || value.split(/[\\/]/).filter(Boolean).at(-1) || "",
        );
      }
    },
  });
  return (
    <WorkspaceDialog
      title="添加本地项目"
      className="add-project-dialog"
      onClose={() => {
        if (!create.isPending) onClose();
      }}
    >
      <form
        onSubmit={(event) => {
          event.preventDefault();
          if (directory.trim() && name.trim() && !create.isPending)
            create.mutate({ name: name.trim(), root_path: directory.trim() });
        }}
      >
        <input
          className="input"
          aria-label="项目名称"
          autoFocus
          maxLength={120}
          required
          placeholder="项目名称"
          value={name}
          onChange={(event) => setName(event.target.value)}
        />
        {selectDirectory ? (
          <button
            type="button"
            className="input mono storage-path"
            aria-label="选择项目目录"
            disabled={picker.isPending || create.isPending}
            onClick={() => picker.mutate()}
          >
            {directory || "选择项目目录"}
          </button>
        ) : (
          <input
            className="input mono"
            aria-label="项目目录"
            required
            placeholder="项目目录"
            value={directory}
            onChange={(event) => setDirectory(event.target.value)}
          />
        )}
        {picker.isError && (
          <QueryError error={picker.error} retry={() => picker.mutate()} />
        )}
        {create.isError && <QueryError error={create.error} />}
        <footer>
          <button
            type="button"
            className="btn-secondary"
            disabled={create.isPending}
            onClick={onClose}
          >
            取消
          </button>
          <button
            className="btn-primary"
            type="submit"
            disabled={!name.trim() || !directory.trim() || create.isPending}
          >
            确认添加
          </button>
        </footer>
      </form>
    </WorkspaceDialog>
  );
}
