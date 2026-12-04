import { useState, type ReactElement, type ReactNode } from "react";
import { ContextMenu } from "@base-ui/react/context-menu";
import { studioApi } from "../../api/studioApi";
import { ProjectSettingsDialog } from "./ProjectSettingsDialog";
import { useQuery } from "@tanstack/react-query";
import { studioQueries, useStudioMutation } from "../../api/studioQueries";
import { Confirm, QueryError } from "../../components/ui";
import { useStudioWorkspace } from "../../state/studioWorkspace";
import type { StudioProject, StudioRoomSummary } from "../../types/studio";
import { AgentIcon } from "./AgentIcon";

interface ProjectNavigation {
  onSelect: (projectID: string, roomID?: string) => void;
}
export function ProjectSidebar({
  projects,
  ...navigation
}: ProjectNavigation & { projects: StudioProject[] }) {
  return (
    <>
      {projects.map((project) => (
        <ProjectGroup key={project.id} project={project} {...navigation} />
      ))}
    </>
  );
}
function SidebarContextMenu({
  trigger,
  children,
}: {
  trigger: ReactElement;
  children: ReactNode;
}) {
  return (
    <ContextMenu.Root>
      <ContextMenu.Trigger render={trigger} />
      <ContextMenu.Portal>
        <ContextMenu.Positioner>
          <ContextMenu.Popup className="project-context-menu">
            {children}
          </ContextMenu.Popup>
        </ContextMenu.Positioner>
      </ContextMenu.Portal>
    </ContextMenu.Root>
  );
}
function ProjectGroup({
  project,
  onSelect,
}: ProjectNavigation & { project: StudioProject }) {
  const roomID = useStudioWorkspace((state) =>
    state.roomCreation === null ? state.roomID : "",
  );
  const [action, setAction] = useState<"settings" | "remove" | null>(null);
  const remove = useStudioMutation(
    [["studio", "projects"]],
    studioApi.deleteProject,
    () => {
      setAction(null);
      const workspace = useStudioWorkspace.getState();
      if (workspace.projectID === project.id) workspace.selectProject("");
    },
  );
  const rooms = useQuery(studioQueries.rooms(project.id));
  return (
    <div>
      <SidebarContextMenu
        trigger={
          <div className="proj-head" tabIndex={0}>
            <span>{project.name}</span>
            <span>{rooms.data?.rooms.length}</span>
          </div>
        }
      >
        <ContextMenu.Item onClick={() => setAction("settings")}>
          项目设置
        </ContextMenu.Item>
        <ContextMenu.Item
          onClick={() => {
            remove.reset();
            setAction("remove");
          }}
        >
          移除项目
        </ContextMenu.Item>
      </SidebarContextMenu>
      {action === "settings" && (
        <ProjectSettingsDialog
          project={project}
          onClose={() => setAction(null)}
        />
      )}
      {action === "remove" && (
        <Confirm
          open
          onClose={() => setAction(null)}
          title={`移除「${project.name}」及其会话记录？`}
          confirmLabel="移除项目"
          danger
          busy={remove.isPending}
          error={remove.error}
          onConfirm={() => remove.mutate(project.id)}
        />
      )}
      {rooms.isError && (
        <QueryError error={rooms.error} retry={() => void rooms.refetch()} />
      )}
      {rooms.data?.rooms.map((room) => (
        <RoomNavItem
          key={room.id}
          room={room}
          selected={roomID === room.id}
          onSelect={() => onSelect(project.id, room.id)}
        />
      ))}
    </div>
  );
}
function RoomNavItem({
  room,
  selected,
  onSelect,
}: {
  room: StudioRoomSummary;
  selected: boolean;
  onSelect: () => void;
}) {
  const [deleting, setDeleting] = useState(false);
  const remove = useStudioMutation(
    [["studio", "rooms", room.project_id]],
    studioApi.deleteRoom,
    () => {
      setDeleting(false);
      const workspace = useStudioWorkspace.getState();
      if (workspace.roomID === room.id) workspace.selectRoom("");
    },
  );
  return (
    <>
      <SidebarContextMenu
        trigger={
          <button
            type="button"
            className={`room-item${selected ? " active" : ""}`}
            data-room={room.id}
            aria-current={selected ? "page" : undefined}
            onClick={onSelect}
          >
            <span className="room-title">{room.title}</span>
            <span className="room-member-icons">
              {room.member_agent_types.map((type, index) => (
                <AgentIcon key={index} type={type} size={12} />
              ))}
            </span>
          </button>
        }
      >
        <ContextMenu.Item
          onClick={() => {
            remove.reset();
            setDeleting(true);
          }}
        >
          删除会话
        </ContextMenu.Item>
      </SidebarContextMenu>
      {deleting && (
        <Confirm
          open
          title={`删除会话「${room.title}」？`}
          confirmLabel="删除会话"
          danger
          busy={remove.isPending}
          error={remove.error}
          onClose={() => setDeleting(false)}
          onConfirm={() => remove.mutate(room.id)}
        />
      )}
    </>
  );
}
