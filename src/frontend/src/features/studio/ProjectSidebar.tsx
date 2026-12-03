import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { ChevronDown, FolderOpen, Trash2, Settings2 } from "lucide-react";
import { studioApi } from "../../api/studioApi";
import { studioQueries, useStudioMutation } from "../../api/studioQueries";
import {
  Confirm,
  EmptyState,
  IconButton,
  Loading,
  QueryError,
} from "../../components/ui";
import type { StudioProject, StudioRoom } from "../../types/studio";
import { useStudioWorkspace } from "../../state/studioWorkspace";
import { ProjectSettingsDialog } from "./ProjectSettingsDialog";

interface ProjectNavigation {
  onSelect: (projectID: string, roomID?: string) => void;
  search: string;
}

export function ProjectSidebar({
  projects,
  onSelect,
  search,
}: ProjectNavigation & { projects: StudioProject[] }) {
  return (
    <div className="project-tree">
      {projects.length ? (
        projects.map((project) => (
          <ProjectGroup
            key={project.id}
            project={project}
            onSelect={onSelect}
            search={search}
          />
        ))
      ) : (
        <EmptyState title="尚未加载项目" icon={<FolderOpen />} />
      )}
    </div>
  );
}
function ProjectGroup({
  project,
  onSelect,
  search,
}: ProjectNavigation & { project: StudioProject }) {
  const projectID = useStudioWorkspace((s) => s.projectID);
  const roomID = useStudioWorkspace((s) => s.roomID);
  const selectProject = useStudioWorkspace((s) => s.selectProject);
  const selected = projectID === project.id;
  const [expanded, setExpanded] = useState<boolean>();
  const showRooms = Boolean(search) || (expanded ?? selected);
  const rooms = useQuery({
    ...studioQueries.rooms(project.id),
    enabled: showRooms,
  });
  const [deleting, setDeleting] = useState(false);
  const [editing, setEditing] = useState(false);
  const remove = useStudioMutation(studioApi.deleteProject, () => {
    setDeleting(false);
    if (selected) selectProject("");
  });
  const projectMatches =
    !search || project.name.toLocaleLowerCase().includes(search);
  const visibleRooms = rooms.data?.rooms.filter(
    (room) => projectMatches || room.title.toLocaleLowerCase().includes(search),
  );
  if (!projectMatches && visibleRooms?.length === 0) return null;
  return (
    <section className="project-group">
      <div className="project-group-head">
        <button
          type="button"
          className="project-name"
          onClick={() => setExpanded(!showRooms)}
          disabled={Boolean(search)}
          aria-expanded={showRooms}
        >
          <ChevronDown size={14} className={showRooms ? "" : "collapsed"} />
          <strong>{project.name}</strong>
        </button>
        <IconButton
          label={`设置项目 ${project.name}`}
          onClick={() => setEditing(true)}
        >
          <Settings2 size={13} />
        </IconButton>
        <IconButton
          label={`移除项目 ${project.name}`}
          onClick={() => {
            remove.reset();
            setDeleting(true);
          }}
        >
          <Trash2 size={13} />
        </IconButton>
      </div>
      {showRooms && (
        <>
          <div className="room-list">
            {rooms.isPending ? (
              <Loading />
            ) : rooms.isError ? (
              <QueryError
                error={rooms.error}
                retry={() => void rooms.refetch()}
              />
            ) : (
              visibleRooms?.map((room) => (
                <RoomNavItem
                  key={room.id}
                  room={room}
                  selected={roomID === room.id}
                  onSelect={() => onSelect(project.id, room.id)}
                />
              ))
            )}
          </div>
        </>
      )}
      {editing && (
        <ProjectSettingsDialog
          project={project}
          onClose={() => setEditing(false)}
        />
      )}
      <Confirm
        open={deleting}
        onClose={() => {
          remove.reset();
          setDeleting(false);
        }}
        title="移除项目？"
        description={`将移除「${project.name}」的聊天室和协作记录，本地项目文件会保留。`}
        confirmLabel="移除项目"
        danger
        busy={remove.isPending}
        error={remove.error}
        onConfirm={() => remove.mutate(project.id)}
      />
    </section>
  );
}

function RoomNavItem({
  room,
  selected,
  onSelect,
}: {
  room: StudioRoom;
  selected: boolean;
  onSelect: () => void;
}) {
  const [deleting, setDeleting] = useState(false);
  const remove = useStudioMutation(studioApi.deleteRoom, () => {
    setDeleting(false);
    const state = useStudioWorkspace.getState();
    if (state.roomID === room.id) state.selectRoom("");
  });
  return (
    <div className="room-nav-row">
      <button
        type="button"
        className={`room-item ${selected ? "active" : ""}`}
        aria-current={selected ? "page" : undefined}
        onClick={onSelect}
      >
        {room.title}
      </button>
      <IconButton
        label={`删除会话 ${room.title}`}
        onClick={() => {
          remove.reset();
          setDeleting(true);
        }}
      >
        <Trash2 size={13} />
      </IconButton>
      {deleting && (
        <Confirm
          open
          title="删除会话？"
          description={`将删除「${room.title}」及其对话记录。`}
          confirmLabel="删除会话"
          danger
          busy={remove.isPending}
          error={remove.error}
          onClose={() => setDeleting(false)}
          onConfirm={() => remove.mutate(room.id)}
        />
      )}
    </div>
  );
}
