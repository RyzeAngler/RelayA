import { lazy, Suspense, useEffect, useState, type CSSProperties } from "react";
import { useQuery } from "@tanstack/react-query";
import { studioQueries } from "../../api/studioQueries";
import { Loading, QueryError } from "../../components/ui";
import { SplitDivider } from "../../components/SplitDivider";
import { useStudioWorkspace } from "../../state/studioWorkspace";
import { NewSessionPage } from "./NewSessionPage";
import { SessionChat } from "./SessionChat";
import { SessionConfigDrawer } from "./SessionConfigDrawer";
import { GitDiffDialog } from "./GitDiffDialog";
import type { RoomDetail } from "../../types/studio";

const TerminalWorkspace = lazy(() =>
  import("./terminal/TerminalWorkspace").then(({ TerminalWorkspace }) => ({
    default: TerminalWorkspace,
  })),
);

export function StudioPage({ openProject }: { openProject: () => void }) {
  const projectID = useStudioWorkspace((state) => state.projectID);
  const roomID = useStudioWorkspace((state) => state.roomID);
  const newProject = useStudioWorkspace((state) => state.newProject);
  const selectProject = useStudioWorkspace((state) => state.selectProject);
  const selectRoom = useStudioWorkspace((state) => state.selectRoom);
  const projects = useQuery(studioQueries.projects());
  const rooms = useQuery(studioQueries.rooms(projectID));
  const room = useQuery(studioQueries.room(roomID));
  useEffect(() => {
    if (newProject !== null || !projects.data) return;
    const list = projects.data.projects;
    if (
      !list.some((project) => project.id === projectID) &&
      projectID !== (list[0]?.id ?? "")
    )
      selectProject(list[0]?.id ?? "");
  }, [newProject, projects.data, projectID, selectProject]);
  useEffect(() => {
    if (newProject !== null || !rooms.data) return;
    const list = rooms.data.rooms;
    if (
      !list.some((item) => item.id === roomID) &&
      roomID !== (list[0]?.id ?? "")
    )
      selectRoom(list[0]?.id ?? "");
  }, [newProject, rooms.data, roomID, selectRoom]);
  if (projects.isError)
    return (
      <QueryError
        error={projects.error}
        retry={() => void projects.refetch()}
      />
    );
  if (projects.isPending) return <Loading />;
  if (newProject !== null || !roomID)
    return (
      <NewSessionPage
        key={newProject ?? projectID}
        initial={newProject ?? projectID}
        projects={projects.data.projects}
        openProject={openProject}
      />
    );
  if (room.isError)
    return <QueryError error={room.error} retry={() => void room.refetch()} />;
  if (!room.data) return <Loading />;
  return (
    <ActiveSession
      key={roomID}
      detail={{ ...room.data, agents: room.data.agents ?? [] }}
    />
  );
}

function ActiveSession({ detail }: { detail: RoomDetail }) {
  const mode = useStudioWorkspace((state) => state.mode);
  const config = useStudioWorkspace((state) => state.configOpen);
  const setConfig = useStudioWorkspace((state) => state.setConfigOpen);
  const setMode = useStudioWorkspace((state) => state.setMode);
  const [chatWidth, setChatWidth] = useState(58);
  const [compactPane, setCompactPane] = useState<"chat" | "terminal">(
    "terminal",
  );
  useEffect(() => {
    if (mode === "chat") setCompactPane("terminal");
  }, [mode]);
  const [diff, setDiff] = useState(false);
  return (
    <div
      className="v3-session"
      data-terminal={mode === "terminal"}
      data-compact-pane={compactPane}
      style={{ "--chat-width": `${chatWidth}%` } as CSSProperties}
    >
      {mode === "terminal" && (
        <div className="compact-pane-switch" role="group" aria-label="会话视图">
          <button
            type="button"
            aria-pressed={compactPane === "chat"}
            onClick={() => setCompactPane("chat")}
          >
            聊天
          </button>
          <button
            type="button"
            aria-pressed={compactPane === "terminal"}
            onClick={() => setCompactPane("terminal")}
          >
            执行
          </button>
        </div>
      )}
      <SessionChat detail={detail} diff={() => setDiff(true)} />
      {mode === "terminal" && (
        <>
          <SplitDivider
            orientation="vertical"
            value={chatWidth}
            onChange={setChatWidth}
            label="调整对话与终端宽度"
          />
          <Suspense fallback={<Loading />}>
            <TerminalWorkspace
              key={detail.room.active_session_id}
              sessionID={detail.room.active_session_id}
              agents={detail.agents}
              onClose={() => {
                setMode("chat");
                document.getElementById("studio-terminal-toggle")?.focus();
              }}
            />
          </Suspense>
        </>
      )}
      {config && (
        <SessionConfigDrawer detail={detail} close={() => setConfig(false)} />
      )}
      {diff && (
        <GitDiffDialog
          roomID={detail.room.id}
          open
          onClose={() => setDiff(false)}
        />
      )}
    </div>
  );
}
