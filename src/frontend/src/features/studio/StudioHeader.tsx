import { HostSettings } from "./HostSettings";
import { useQuery } from "@tanstack/react-query";
import { studioQueries } from "../../api/studioQueries";
import { useStudioWorkspace } from "../../state/studioWorkspace";

function useSelectedRoomID() {
  return useStudioWorkspace((state) =>
    state.roomCreation === null ? state.roomID : "",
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
        className={`top-icon-btn has-tip tip-bottom ${terminal ? "active" : ""}`}
        data-tip="运行窗口 (⌘J)"
        id="studio-terminal-toggle"
        aria-label="运行窗口"
        aria-keyshortcuts="Meta+J Control+J"
        aria-expanded={terminal}
        onClick={() => setMode(terminal ? "chat" : "terminal")}
      >
        <svg
          width="14"
          height="14"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          strokeWidth="1.8"
          aria-hidden
        >
          <polyline points="4 17 10 11 4 5" />
          <line x1="12" y1="19" x2="20" y2="19" />
        </svg>
      </button>
      <button
        type="button"
        className="top-icon-btn has-tip tip-bottom"
        data-tip="会话配置"
        aria-label="会话配置"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
      >
        <svg
          width="14"
          height="14"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          strokeWidth="1.8"
          aria-hidden
        >
          {[
            [6, 9],
            [12, 15],
            [18, 11],
          ].map(([y, x]) => (
            <g key={y}>
              <line x1="4" y1={y} x2="20" y2={y} />
              <circle cx={x} cy={y} r="2" fill="var(--bg-frame)" />
            </g>
          ))}
        </svg>
      </button>
    </>
  );
}
