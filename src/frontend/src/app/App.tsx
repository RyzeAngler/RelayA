import {
  Component,
  Suspense,
  lazy,
  useEffect,
  useState,
  type ErrorInfo,
  type ReactNode,
} from "react";
import { Menu } from "@base-ui/react/menu";
import { Tooltip } from "@base-ui/react/tooltip";
import { useQuery } from "@tanstack/react-query";
import { Network, Settings, Sparkles } from "lucide-react";
import { Toaster } from "sonner";
import { useShallow } from "zustand/react/shallow";
import { queries, useEventSync } from "../api/queries";
import {
  Avatar,
  Badge,
  Button,
  Confirm,
  EmptyState,
  Loading,
} from "../components/ui";
import { TasksPage } from "../features/tasks/TasksPage";
import {
  useWorkspace,
  type NetworkCenter,
  type Page,
} from "../state/workspace";

const TeamPage = lazy(() =>
  import("../features/team/TeamPage").then((module) => ({
    default: module.TeamPage,
  })),
);
const AgentsPage = lazy(() =>
  import("../features/agents/AgentsPage").then((module) => ({
    default: module.AgentsPage,
  })),
);
const SettingsPage = lazy(() =>
  import("../features/settings/SettingsPage").then((module) => ({
    default: module.SettingsPage,
  })),
);
const NetworkDialog = lazy(() =>
  import("../features/network/NetworkDialog").then((module) => ({
    default: module.NetworkDialog,
  })),
);
const navigation: { page: Page; label: string }[] = [
  { page: "tasks", label: "任务" },
  { page: "team", label: "组织" },
  { page: "agents", label: "智能体" },
];
type Destination = { page: Page; taskId?: string };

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
  const node = useQuery(queries.node());
  const isLiveSync = useEventSync();
  const [network, setNetwork] = useState<NetworkCenter | null>(null);
  const [networkLoaded, setNetworkLoaded] = useState(false);
  const [pendingNavigation, setPendingNavigation] =
    useState<Destination | null>(null);
  const showNetwork = (center: NetworkCenter) => {
    setNetworkLoaded(true);
    setNetwork(center);
  };
  const go = (destination: Destination) => {
    if (destination.taskId) openTask(destination.taskId);
    else navigate(destination.page);
    window.scrollTo({ top: 0 });
  };
  const requestNavigation = (destination: Destination) => {
    if (destination.page === page && !destination.taskId) return;
    if (settingsDirty) setPendingNavigation(destination);
    else go(destination);
  };
  useEffect(() => {
    const beforeUnload = (event: BeforeUnloadEvent) => {
      if (useWorkspace.getState().settingsDirty) event.preventDefault();
    };
    const pointer = () => {
      document.documentElement.dataset.input = "pointer";
    };
    const keyboard = (event: KeyboardEvent) => {
      if (
        event.key === "Tab" ||
        event.key === "Enter" ||
        event.key === "Escape"
      )
        document.documentElement.dataset.input = "keyboard";
    };
    window.addEventListener("beforeunload", beforeUnload);
    window.addEventListener("pointerdown", pointer);
    window.addEventListener("keydown", keyboard);
    return () => {
      window.removeEventListener("beforeunload", beforeUnload);
      window.removeEventListener("pointerdown", pointer);
      window.removeEventListener("keydown", keyboard);
    };
  }, []);
  return (
    <Tooltip.Provider delay={500}>
      <div className="app-shell">
        <a className="skip-link" href="#main-content">
          跳转到内容
        </a>
        <header className="app-header surface">
          <button
            className="brand"
            type="button"
            onClick={() => requestNavigation({ page: "tasks" })}
            aria-label="RelayA 任务主页"
          >
            <Sparkles size={29} strokeWidth={1.9} />
            <span>RelayA</span>
          </button>
          <nav className="main-navigation" aria-label="主导航">
            {navigation.map((item) => (
              <button
                key={item.page}
                type="button"
                className={page === item.page ? "active" : ""}
                aria-current={page === item.page ? "page" : undefined}
                onClick={() => requestNavigation({ page: item.page })}
              >
                {item.label}
              </button>
            ))}
          </nav>
          <div className="header-account">
            <span
              className="service-status"
              title={
                node.isError
                  ? "本机连接异常"
                  : isLiveSync
                    ? "实时同步"
                    : "轮询同步"
              }
            >
              <Badge
                tone={node.isError ? "red" : node.data ? "green" : "neutral"}
              >
                {node.isError ? "连接异常" : node.data ? "本机在线" : "连接中"}
              </Badge>
            </span>
            <Menu.Root>
              <Menu.Trigger className="profile-trigger" aria-label="账户菜单">
                <Avatar
                  name={node.data?.person.display_name ?? ""}
                  src={node.data?.person.avatar_url}
                  size="small"
                />
              </Menu.Trigger>
              <Menu.Portal>
                <Menu.Positioner
                  sideOffset={12}
                  align="end"
                  className="menu-positioner"
                >
                  <Menu.Popup className="menu account-menu">
                    <div className="menu-profile">
                      <strong>
                        {node.data?.person.display_name || "本机身份"}
                      </strong>
                      <small>{node.data?.device.name || "RelayA"}</small>
                    </div>
                    <Menu.Item
                      className="menu-item"
                      disabled={!node.data?.person.person_id}
                      onClick={() => {
                        if (node.data)
                          showNetwork({
                            kind: "person",
                            id: node.data.person.person_id,
                          });
                      }}
                    >
                      <Network size={17} />
                      我的协作网络
                    </Menu.Item>
                    <Menu.Item
                      className="menu-item"
                      onClick={() => requestNavigation({ page: "settings" })}
                    >
                      <Settings size={17} />
                      设置
                    </Menu.Item>
                  </Menu.Popup>
                </Menu.Positioner>
              </Menu.Portal>
            </Menu.Root>
          </div>
        </header>
        <main id="main-content" className="main-content">
          <AppBoundary>
            <Suspense fallback={<Loading />}>
              {page === "tasks" ? (
                <TasksPage onNetwork={showNetwork} />
              ) : page === "team" ? (
                <TeamPage onNetwork={showNetwork} />
              ) : page === "agents" ? (
                <AgentsPage />
              ) : (
                <SettingsPage
                  onNavigate={(page) => requestNavigation({ page })}
                />
              )}
            </Suspense>
          </AppBoundary>
        </main>
        {networkLoaded && (
          <Suspense fallback={<Loading label="正在打开协作网络" />}>
            <NetworkDialog
              center={network}
              onClose={() => setNetwork(null)}
              onOpenTask={(taskId) =>
                requestNavigation({ page: "tasks", taskId })
              }
            />
          </Suspense>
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
        <Toaster
          position="bottom-center"
          closeButton
          toastOptions={{ className: "app-toast", duration: 4000 }}
        />
      </div>
    </Tooltip.Provider>
  );
}

class AppBoundary extends Component<
  { children: ReactNode },
  { error: boolean }
> {
  state = { error: false };
  static getDerivedStateFromError() {
    return { error: true };
  }
  componentDidCatch(error: Error, info: ErrorInfo) {
    console.error("RelayA rendering failed", error, info.componentStack);
  }
  render() {
    return this.state.error ? (
      <EmptyState
        title="页面暂时无法显示"
        action={
          <Button onClick={() => window.location.reload()}>重新加载</Button>
        }
      />
    ) : (
      this.props.children
    );
  }
}
