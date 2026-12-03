import { useState, useEffect } from "react";
import { Tooltip } from "@base-ui/react/tooltip";
import { useQueries, useQuery } from "@tanstack/react-query";
import { Toaster } from "sonner";
import { useShallow } from "zustand/react/shallow";
import { queries, useEventSync } from "../api/queries";
import { studioQueries } from "../api/studioQueries";
import { useStudioEventSync } from "../api/studioEventStream";
import { useDesktopServices } from "../api/useDesktopServices";
import { Confirm } from "../components/ui";
import {
  useWorkspace,
  type NetworkCenter,
  type Page,
} from "../state/workspace";
import { AppHeader } from "./AppHeader";
import { ServiceBanner } from "./ServiceBanner";
import { WorkspaceSidebar, workspaceEntries } from "./WorkspaceSidebar";
import { CommandPalette, type WorkspaceCommand } from "./CommandPalette";
import { useWorkspaceShortcuts } from "./useWorkspaceShortcuts";
import { WorkspaceContent } from "./WorkspaceContent";
import { useStudioWorkspace } from "../state/studioWorkspace";
import { ProjectSidebar } from "../features/studio/ProjectSidebar";
import { LoadProjectDialog } from "../features/studio/ProjectDialogs";
import {
  StudioHeaderActions,
  StudioHeaderTitle,
} from "../features/studio/StudioHeader";
type Destination = { page: Page; taskId?: string; select?: () => void };

export function App() {
  const { page, navigate, settingsDirty, openTask, setSettingsDirty } =
    useWorkspace(
      useShallow((state) => ({
        page: state.page,
        navigate: state.navigate,
        settingsDirty: state.settingsDirty,
        openTask: state.openTask,
        setSettingsDirty: state.setSettingsDirty,
      })),
    );
  const services = useDesktopServices();
  const hubReady = services.state.hub.status === "ready";
  const studioReady = services.state.studio.status === "ready";
  const projects = useQuery({
    ...studioQueries.projects(),
    enabled: studioReady,
  });
  const projectList = projects.data?.projects ?? [];
  const projectRooms = useQueries({
    queries: projectList.map((project) => studioQueries.rooms(project.id)),
  });
  const terminalOpen = useStudioWorkspace((state) => state.mode === "terminal");
  const collapseQuery = terminalOpen
    ? "(max-width: 900px)"
    : "(max-width: 620px)";
  const [narrow, setNarrow] = useState(
    () => window.matchMedia(collapseQuery).matches,
  );
  const [wideCollapsed, setWideCollapsed] = useState(false);
  const [compactCollapsed, setCompactCollapsed] = useState(true);
  useEffect(() => {
    const query = window.matchMedia(collapseQuery);
    const resize = () => {
      setNarrow(query.matches);
      if (!query.matches) setCompactCollapsed(true);
    };
    resize();
    query.addEventListener("change", resize);
    return () => query.removeEventListener("change", resize);
  }, [collapseQuery]);
  const compactSession = narrow && page === "studio";
  const collapsed = compactSession ? compactCollapsed : wideCollapsed;
  const setCollapsed = compactSession ? setCompactCollapsed : setWideCollapsed;
  const [treeSearch, setTreeSearch] = useState("");
  const [palette, setPalette] = useState(false);
  const [openingProject, setOpeningProject] = useState(false);
  const node = useQuery({ ...queries.node(), enabled: hubReady });
  const health = useQuery({ ...studioQueries.health(), enabled: studioReady });
  useEventSync();
  useStudioEventSync();
  const [network, setNetwork] = useState<NetworkCenter | null>(null);
  const [pendingNavigation, setPendingNavigation] =
    useState<Destination | null>(null);
  const showNetwork = (center: NetworkCenter) => {
    requestNavigation({ page: "network", select: () => setNetwork(center) });
  };
  const go = (destination: Destination) => {
    if (destination.taskId) openTask(destination.taskId);
    else navigate(destination.page);
    destination.select?.();
    document.getElementById("main-content")?.scrollTo?.({ top: 0 });
  };
  const requestNavigation = (destination: Destination) => {
    if (destination.page === page && !destination.taskId && !destination.select)
      return;
    if (settingsDirty) setPendingNavigation(destination);
    else go(destination);
  };
  useWorkspaceShortcuts(setPalette, setCollapsed);
  const selectSession = (projectID: string, roomID = "") => {
    requestNavigation({
      page: "studio",
      select: () => {
        const state = useStudioWorkspace.getState();
        if (state.projectID !== projectID) state.selectProject(projectID);
        if (roomID) {
          state.selectRoom(roomID);
          setCompactCollapsed(true);
        }
      },
    });
  };
  const beginCreate = (projectID?: string) => {
    const chosen =
      projectID ||
      useStudioWorkspace.getState().projectID ||
      projectList[0]?.id;
    requestNavigation({
      page: "studio",
      select: () => useStudioWorkspace.getState().startRoom(chosen ?? ""),
    });
  };
  const commands: WorkspaceCommand[] = [
    { id: "new", label: "新建会话", run: () => beginCreate() },
    { id: "open", label: "添加项目", run: () => setOpeningProject(true) },
    ...workspaceEntries.map(({ page: target, label }) => ({
      id: target,
      label,
      run: () => requestNavigation({ page: target }),
    })),
    ...projectList.flatMap((project, index) =>
      (projectRooms[index]?.data?.rooms ?? []).map((room) => ({
        id: room.id,
        label: room.title,
        hint: project.name,
        run: () => selectSession(project.id, room.id),
      })),
    ),
  ];
  const localPage = ["studio", "agents", "monitor"].includes(page);
  const requiredService = localPage
    ? services.state.studio
    : services.state.hub;
  return (
    <Tooltip.Provider delay={500}>
      <div className="app-shell v3-shell">
        <a className="skip-link" href="#main-content">
          跳转到内容
        </a>
        <div className="v3-workspace">
          {!collapsed && (
            <WorkspaceSidebar
              page={page}
              hub={
                services.state.hub.status === "failed" || node.isError
                  ? "failed"
                  : hubReady && node.data
                    ? "ready"
                    : "connecting"
              }
              studio={
                services.state.studio.status === "failed" || health.isError
                  ? "failed"
                  : studioReady && health.data
                    ? "ready"
                    : "connecting"
              }
              onNavigate={(target) => requestNavigation({ page: target })}
              onNew={() => beginCreate()}
              onOpen={() => setOpeningProject(true)}
              onPalette={() => setPalette(true)}
              search={treeSearch}
              onSearch={setTreeSearch}
            >
              <ProjectSidebar
                projects={projectList}
                onSelect={selectSession}
                search={treeSearch.trim().toLocaleLowerCase()}
              />
              {projects.isError && (
                <button
                  type="button"
                  className="v3-nav-item"
                  onClick={() => void projects.refetch()}
                >
                  项目列表加载失败，重试
                </button>
              )}
            </WorkspaceSidebar>
          )}
          <div className="v3-content">
            <AppHeader
              collapsed={collapsed}
              toggleSidebar={() => setCollapsed(!collapsed)}
              center={
                page === "studio" && studioReady ? (
                  <StudioHeaderTitle />
                ) : (
                  (workspaceEntries.find(({ page: target }) => target === page)
                    ?.label ?? (localPage ? "工作台" : "跨机协作"))
                )
              }
              actions={
                page === "studio" && studioReady ? (
                  <StudioHeaderActions />
                ) : undefined
              }
            />
            {services.state.hub.status === "failed" && localPage && (
              <ServiceBanner
                service={services.state.hub}
                name="Hub"
                restart={() => services.restart("hub")}
              />
            )}
            {services.state.studio.status === "failed" && !localPage && (
              <ServiceBanner
                service={services.state.studio}
                name="Studio"
                restart={() => services.restart("studio")}
              />
            )}
            <main
              id="main-content"
              className={`main-content ${localPage ? "studio-main-content" : ""}`}
            >
              <WorkspaceContent
                page={page}
                service={requiredService}
                desktopServices={services}
                localPage={localPage}
                restart={() => services.restart(localPage ? "studio" : "hub")}
                onNetwork={showNetwork}
                networkCenter={network}
                onOpenTask={(taskId) =>
                  requestNavigation({ page: "tasks", taskId })
                }
                onOpenProject={() => setOpeningProject(true)}
                onNavigate={(page) =>
                  requestNavigation({
                    page,
                    select:
                      page === "network" ? () => setNetwork(null) : undefined,
                  })
                }
              />
            </main>
          </div>
        </div>
        {palette && (
          <CommandPalette commands={commands} close={() => setPalette(false)} />
        )}
        {openingProject && (
          <LoadProjectDialog
            onClose={() => setOpeningProject(false)}
            onCreated={(project) => {
              if (useStudioWorkspace.getState().newProject !== null)
                beginCreate(project.id);
              else selectSession(project.id);
            }}
          />
        )}
        <Confirm
          open={pendingNavigation !== null}
          title="离开设置？"
          description="还有未保存的更改，离开后将丢弃这些更改。"
          confirmLabel="放弃更改并离开"
          onClose={() => setPendingNavigation(null)}
          onConfirm={() => {
            if (pendingNavigation) {
              setSettingsDirty(false);
              go(pendingNavigation);
              setPendingNavigation(null);
            }
          }}
        />
        <WorkspaceToaster />
      </div>
    </Tooltip.Provider>
  );
}

function WorkspaceToaster() {
  return (
    <Toaster
      position="bottom-center"
      closeButton
      toastOptions={{ className: "app-toast", duration: 4000 }}
    />
  );
}
