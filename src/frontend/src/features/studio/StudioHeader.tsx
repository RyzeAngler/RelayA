import { HostSettings } from "./HostSettings";
import { Settings2, SquareTerminal } from "lucide-react";
import { useQuery } from "@tanstack/react-query";
import { studioQueries } from "../../api/studioQueries";
import { useStudioWorkspace } from "../../state/studioWorkspace";

function useSelectedRoomID() {
  return useStudioWorkspace((state) =>
    state.newProject === null ? state.roomID : "",
  );
}

export function StudioHeaderTitle() {
  const roomID = useSelectedRoomID();
  const room = useQuery(studioQueries.room(roomID));
  const members = room.data?.agents
    ?.map((agent) =>
      [agent.display_name, agent.model_name].filter(Boolean).join(" · "),
    )
    .join(" / ");
  return (
    <>
      <span>{room.data?.room.title ?? (roomID ? "会话" : "新建会话")}</span>
      {members && (
        <span className="v3-toolbar-meta" title={members}>
          {members}
        </span>
      )}
    </>
  );
}

export function StudioHeaderActions() {
  const roomID = useSelectedRoomID();
  const open = useStudioWorkspace((state) => state.configOpen);
  const setOpen = useStudioWorkspace((state) => state.setConfigOpen);
  const terminal = useStudioWorkspace((state) => state.mode === "terminal");
  const setMode = useStudioWorkspace((state) => state.setMode);
  const room = useQuery(studioQueries.room(roomID));
  if (!roomID) return null;
  return (
    <>
      {room.data && <HostSettings key={roomID} detail={room.data} />}
      <button
        type="button"
        className="v3-nav-item"
        id="studio-terminal-toggle"
        aria-label="终端"
        aria-keyshortcuts="Meta+J Control+J"
        aria-expanded={terminal}
        onClick={() => setMode(terminal ? "chat" : "terminal")}
      >
        <SquareTerminal size={14} />{" "}
        <span className="studio-action-label">终端</span> <kbd>⌘J</kbd>
      </button>
      <button
        type="button"
        className="v3-nav-item"
        aria-label="会话配置"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
      >
        <Settings2 size={14} />{" "}
        <span className="studio-action-label">会话配置</span>
      </button>
    </>
  );
}
