import { useState } from "react";
import { studioApi } from "../../api/studioApi";
import { useStudioMutation } from "../../api/studioQueries";
import { Button, Modal, QueryError } from "../../components/ui";
import { DirectoryPickerField } from "../../components/PathPickerFields";
import type { StudioProject, StudioRoom } from "../../types/studio";

export function LoadProjectDialog({
  onClose,
  onCreated,
}: {
  onClose: () => void;
  onCreated: (project: StudioProject) => void;
}) {
  const [name, setName] = useState("");
  const [directory, setDirectory] = useState("");
  const create = useStudioMutation(studioApi.createProject, (project) => {
    onCreated(project);
    onClose();
  });
  return (
    <Modal open title="加载本地项目" onClose={onClose} busy={create.isPending}>
      <form
        className="studio-form"
        onSubmit={(event) => {
          event.preventDefault();
          if (directory)
            create.mutate({ name: name.trim(), root_path: directory });
        }}
      >
        <label>
          项目名称
          <input
            required
            value={name}
            onChange={(event) => setName(event.target.value)}
            autoFocus
            maxLength={120}
          />
        </label>
        <DirectoryPickerField
          label="项目目录"
          value={directory}
          disabled={create.isPending}
          onChange={(value) => {
            setDirectory(value);
            if (!name)
              setName(value.split(/[\\/]/).filter(Boolean).at(-1) ?? "");
          }}
        />
        {create.isError && (
          <QueryError
            error={create.error}
            retry={() =>
              create.mutate({ name: name.trim(), root_path: directory })
            }
          />
        )}
        <footer className="dialog-actions">
          <Button onClick={onClose}>返回</Button>
          <Button
            type="submit"
            variant="primary"
            busy={create.isPending}
            disabled={!name.trim() || !directory.trim()}
          >
            加载项目
          </Button>
        </footer>
      </form>
    </Modal>
  );
}
export function CreateRoomDialog({
  projectID,
  onClose,
  onCreated,
}: {
  projectID: string;
  onClose: () => void;
  onCreated: (room: StudioRoom) => void;
}) {
  const [title, setTitle] = useState("");
  const create = useStudioMutation(
    (value: string) => studioApi.createRoom(projectID, value),
    (room) => {
      onCreated(room);
      onClose();
    },
  );
  return (
    <Modal open title="新建聊天室" onClose={onClose} busy={create.isPending}>
      <form
        className="studio-form"
        onSubmit={(event) => {
          event.preventDefault();
          create.mutate(title.trim());
        }}
      >
        <label>
          聊天室名称
          <input
            autoFocus
            required
            maxLength={120}
            value={title}
            onChange={(event) => setTitle(event.target.value)}
          />
        </label>
        {create.isError && (
          <QueryError
            error={create.error}
            retry={() => create.mutate(title.trim())}
          />
        )}
        <footer className="dialog-actions">
          <Button onClick={onClose}>返回</Button>
          <Button
            type="submit"
            variant="primary"
            busy={create.isPending}
            disabled={!title.trim()}
          >
            创建聊天室
          </Button>
        </footer>
      </form>
    </Modal>
  );
}
