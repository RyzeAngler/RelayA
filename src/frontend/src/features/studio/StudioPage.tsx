import "./workspace.css";
import { AnimatePresence } from "motion/react";
import { lazy, Suspense, useEffect, useState, type CSSProperties } from "react";
import { useQuery } from "@tanstack/react-query";
import { studioQueries } from "../../api/studioQueries";
import { SplitDivider } from "../../components/SplitDivider";
import { Loading, QueryError } from "../../components/ui";
import { useStudioWorkspace } from "../../state/studioWorkspace";
import { NewSessionPage } from "./NewSessionPage";
import { SessionChat } from "./SessionChat";
import { SessionConfigDrawer } from "./SessionConfigDrawer";
import type { RoomDetail } from "../../types/studio";

const TerminalWorkspace = lazy(() =>
  import("./terminal/TerminalWorkspace").then(({ TerminalWorkspace }) => ({
    default: TerminalWorkspace,
  })),
);

export function StudioPage({ openProject }: { openProject: () => void }) {
  const projectID = useStudioWorkspace((state) => state.projectID);
  const roomID = useStudioWorkspace((state) => state.roomID);
  const roomCreation = useStudioWorkspace((state) => state.roomCreation);
  const selectProject = useStudioWorkspace((state) => state.selectProject);
  const selectRoom = useStudioWorkspace((state) => state.selectRoom);
  const projects = useQuery(studioQueries.projects());
  const rooms = useQuery(studioQueries.rooms(projectID));
  const room = useQuery(studioQueries.room(roomID));
  useEffect(() => {
    if (roomCreation !== null || !projects.data) return;
    const list = projects.data.projects;
    if (
      !list.some((project) => project.id === projectID) &&
      projectID !== (list[0]?.id ?? "")
    )
      selectProject(list[0]?.id ?? "");
  }, [roomCreation, projects.data, projectID, selectProject]);
  useEffect(() => {
    if (roomCreation !== null || !rooms.data) return;
    const list = rooms.data.rooms;
    if (
      !list.some((item) => item.id === roomID) &&
      roomID !== (list[0]?.id ?? "")
    )
      selectRoom(list[0]?.id ?? "");
  }, [roomCreation, rooms.data, roomID, selectRoom]);
  if (projects.isError)
    return (
      <QueryError
        error={projects.error}
        retry={() => void projects.refetch()}
      />
    );
  if (projects.isPending) return <Loading />;
  if (roomCreation !== null || !roomID)
    return (
      <NewSessionPage
        key={roomCreation?.projectID ?? projectID}
        initial={roomCreation?.projectID ?? projectID}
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
  const [chatSplit, setChatSplit] = useState(65);
  return (
    <div
      className="studio-session-layout"
      data-terminal={mode === "terminal"}
      style={
        mode === "terminal"
          ? ({ "--run-col-width": `${100 - chatSplit}%` } as CSSProperties)
          : undefined
      }
    >
      <SessionChat detail={detail} />
      {mode === "terminal" && (
        <SplitDivider
          orientation="vertical"
          value={chatSplit}
          onChange={(next) => setChatSplit(Math.min(76, Math.max(45, next)))}
          label="调整运行窗口宽度"
        />
      )}
      <AnimatePresence initial={false}>
        {mode === "terminal" && (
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
        )}
      </AnimatePresence>
      <AnimatePresence>
        {config && (
          <SessionConfigDrawer detail={detail} close={() => setConfig(false)} />
        )}
      </AnimatePresence>
    </div>
  );
}
