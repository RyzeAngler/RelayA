import { useState, useEffect } from "react";
import { AnimatePresence } from "motion/react";
import { Tooltip } from "@base-ui/react/tooltip";
import { useQueries, useQuery } from "@tanstack/react-query";
import { Toaster } from "sonner";
import { useShallow } from "zustand/react/shallow";
import { useEventSync } from "../api/queries";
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
import {
  WorkspaceRail,
  WorkspaceSidebar,
  workspaceEntries,
} from "./WorkspaceSidebar";
import { CommandPalette, type WorkspaceCommand } from "./CommandPalette";
import { useWorkspaceShortcuts } from "./useWorkspaceShortcuts";
import { WorkspaceContent } from "./WorkspaceContent";
import { useStudioWorkspace } from "../state/studioWorkspace";
import { ProjectSidebar } from "../features/studio/ProjectSidebar";
import { LoadProjectDialog } from "../features/studio/ProjectDialogs";
import { StudioHeaderActions } from "../features/studio/StudioHeader";
type HubPage = "tasks" | "team" | "network";
function isHubPage(page: Page): page is HubPage {
  return page === "tasks" || page === "team" || page === "network";
}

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
  const [space, setSpace] = useState<"studio" | "hub">("hub");
  const [hubPage, setHubPage] = useState<HubPage>("tasks");
  const workspaceHome = space === "hub" ? hubPage : "studio";
  const switchDestination =
    page === "studio" ? hubPage : isHubPage(page) ? "studio" : workspaceHome;
  const studioReady = services.state.studio.status === "ready";
  const projects = useQuery({
    ...studioQueries.projects(),
    enabled: studioReady,
  });
  const projectList = projects.data?.projects ?? [];
  const [palette, setPalette] = useState(false);
  const projectRooms = useQueries({
    queries:
      palette && studioReady
        ? projectList.map((project) => studioQueries.rooms(project.id))
        : [],
  });
  const collapseQuery = "(max-width: 900px)";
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
  const showProjectNavigation = page === "studio";
  const compactSession = narrow;
  const collapsed = compactSession ? compactCollapsed : wideCollapsed;
  const setCollapsed = compactSession ? setCompactCollapsed : setWideCollapsed;
  const [openConnection, setOpenConnection] = useState(false);
  const [openingProject, setOpeningProject] = useState(false);
  useEventSync();
  useStudioEventSync();
  const [network, setNetwork] = useState<NetworkCenter | null>(null);
  const [pendingNavigation, setPendingNavigation] =
    useState<Destination | null>(null);
  const showNetwork = (center: NetworkCenter) => {
    requestNavigation({ page: "network", select: () => setNetwork(center) });
  };
  const go = (destination: Destination) => {
    if (isHubPage(destination.page)) {
      setSpace("hub");
      setHubPage(destination.page);
    }
    if (["studio", "monitor"].includes(destination.page)) setSpace("studio");
    if (destination.taskId) openTask(destination.taskId);
    else navigate(destination.page);
    setOpenConnection(false);
    destination.select?.();
    document.getElementById("main-content")?.scrollTo?.({ top: 0 });
  };
  const requestNavigation = (destination: Destination) => {
    if (destination.page === page && !destination.taskId && !destination.select)
      return;
    if (settingsDirty) setPendingNavigation(destination);
    else go(destination);
  };
  useWorkspaceShortcuts(
    setPalette,
    showProjectNavigation ? setCollapsed : undefined,
  );
  const selectSession = (projectID: string, roomID = "") => {
    requestNavigation({
      page: "studio",
      select: () => {
        const state = useStudioWorkspace.getState();
        setCompactCollapsed(true);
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
      select: () => {
        setCompactCollapsed(true);
        useStudioWorkspace.getState().startRoom(chosen);
      },
    });
  };
  const navigateFromRail = (target: Page) => {
    requestNavigation({
      page: target,
      select: target === "network" ? () => setNetwork(null) : undefined,
    });
  };
  const commands: WorkspaceCommand[] = [
    { id: "new", label: "新建会话", run: () => beginCreate() },
    { id: "open", label: "添加项目", run: () => setOpeningProject(true) },
    {
      id: "studio",
      label: "本机工作台",
      run: () => requestNavigation({ page: "studio" }),
    },
    ...projectList.map((project) => ({
      id: project.id,
      label: project.name,
      run: () => selectSession(project.id),
    })),
    ...workspaceEntries.map(({ page: target, label }) => ({
      id: target,
      label,
      run: () => navigateFromRail(target),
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
      <div
        className="desktop-frame"
        data-space={space}
        data-platform={
          /Mac.*Electron/.test(navigator.userAgent)
            ? "mac"
            : /Windows.*Electron/.test(navigator.userAgent)
              ? "windows"
              : "other"
        }
      >
        <div className="ambient-aurora" aria-hidden="true" />
        <a className="skip-link" href="#main-content">
          跳转到内容
        </a>
        <AppHeader
          collapsed={collapsed}
          toggleSidebar={
            showProjectNavigation ? () => setCollapsed(!collapsed) : undefined
          }
          center={
            page === "studio" ? (
              <button
                type="button"
                className="top-search-pill"
                aria-label="命令面板"
                onClick={() => setPalette(true)}
              >
                <span>搜索项目与会话...</span>
                <span className="mono">⌘K</span>
              </button>
            ) : (
              <span className="top-caption">
                {workspaceEntries.find((entry) => entry.page === page)?.title}
              </span>
            )
          }
          actions={
            page === "studio" && studioReady ? (
              <StudioHeaderActions />
            ) : isHubPage(page) ? (
              <button
                type="button"
                className="chip-btn"
                onClick={() =>
                  requestNavigation({
                    page: "settings",
                    select: () => setOpenConnection(true),
                  })
                }
              >
                连接与密钥 ⚙
              </button>
            ) : undefined
          }
        />
        <div className="frame-body">
          <WorkspaceRail
            page={page}
            hub={space === "hub"}
            onSwitch={() => requestNavigation({ page: switchDestination })}
            onNavigate={navigateFromRail}
          />
          <div className="workspace-card">
            {showProjectNavigation && narrow && !collapsed && (
              <button
                type="button"
                className="project-scrim"
                aria-label="关闭项目栏"
                onClick={() => setCollapsed(true)}
              />
            )}
            <AnimatePresence initial={false}>
              {showProjectNavigation && !collapsed && (
                <WorkspaceSidebar
                  onNew={() => beginCreate()}
                  onOpen={() => setOpeningProject(true)}
                >
                  <ProjectSidebar
                    projects={projectList}
                    onSelect={selectSession}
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
            </AnimatePresence>
            <div className="workspace-content">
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
                  openConnection={openConnection}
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
                />
              </main>
            </div>
          </div>
        </div>
        {palette && (
          <CommandPalette commands={commands} close={() => setPalette(false)} />
        )}
        {openingProject && (
          <LoadProjectDialog
            onClose={() => setOpeningProject(false)}
            onCreated={(project) => {
              if (useStudioWorkspace.getState().roomCreation !== null)
                beginCreate(project.id);
              else selectSession(project.id);
            }}
          />
        )}
        <Confirm
          open={pendingNavigation !== null}
          title="离开设置？"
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
