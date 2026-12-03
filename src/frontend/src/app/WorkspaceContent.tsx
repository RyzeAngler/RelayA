import { lazy, Suspense } from "react";
import { ServiceUnavailable } from "../components/ServiceUnavailable";
import { AppBoundary } from "../components/AppBoundary";
import { Loading } from "../components/ui";
import type { ServiceState } from "../lib/desktopBridge";
import type { NetworkCenter, Page } from "../state/workspace";

const StudioPage = lazy(() =>
  import("../features/studio/StudioPage").then(({ StudioPage }) => ({
    default: StudioPage,
  })),
);
const AgentsPage = lazy(() =>
  import("../features/agents/AgentsPage").then(({ AgentsPage }) => ({
    default: AgentsPage,
  })),
);
const MonitorPage = lazy(() =>
  import("../features/monitor/MonitorPage").then(({ MonitorPage }) => ({
    default: MonitorPage,
  })),
);
const TasksPage = lazy(() =>
  import("../features/tasks/TasksPage").then(({ TasksPage }) => ({
    default: TasksPage,
  })),
);
const TeamPage = lazy(() =>
  import("../features/team/TeamPage").then(({ TeamPage }) => ({
    default: TeamPage,
  })),
);
const HubAgentsPanel = lazy(() =>
  import("../features/agents/HubAgentsPanel").then(({ HubAgentsPanel }) => ({
    default: HubAgentsPanel,
  })),
);
const SettingsPage = lazy(() =>
  import("../features/settings/SettingsPage").then(({ SettingsPage }) => ({
    default: SettingsPage,
  })),
);
const NetworkPage = lazy(() =>
  import("../features/network/NetworkDialog").then(({ NetworkPage }) => ({
    default: NetworkPage,
  })),
);

import type { DesktopServices } from "../api/useDesktopServices";

const collaborationTabs = [
  { page: "tasks", label: "任务" },
  { page: "team", label: "组织" },
  { page: "network", label: "协作网络" },
  { page: "hub-agents", label: "跨机智能体" },
] as const;

interface WorkspaceContentProps {
  page: Page;
  service: ServiceState;
  desktopServices: DesktopServices;
  localPage: boolean;
  restart: () => Promise<unknown>;
  onNetwork: (center: NetworkCenter) => void;
  networkCenter: NetworkCenter | null;
  onOpenTask: (id: string) => void;
  onNavigate: (page: Page) => void;
  onOpenProject: () => void;
}

export function WorkspaceContent(props: WorkspaceContentProps) {
  const { page, service, localPage, restart } = props;
  return (
    <AppBoundary key={`${page}-${service.status}`}>
      <Suspense fallback={<Loading />}>
        {service.status === "ready" ? (
          <>
            {collaborationTabs.some((tab) => tab.page === page) && (
              <nav className="v3-section-tabs page" aria-label="跨机协作">
                {collaborationTabs.map((tab) => (
                  <button
                    type="button"
                    key={tab.page}
                    aria-current={page === tab.page ? "page" : undefined}
                    onClick={() => props.onNavigate(tab.page)}
                  >
                    {tab.label}
                  </button>
                ))}
              </nav>
            )}
            <WorkspacePage {...props} />
          </>
        ) : (
          <ServiceUnavailable
            service={service}
            serviceName={localPage ? "工作台" : "跨机"}
            restart={restart}
          />
        )}
      </Suspense>
    </AppBoundary>
  );
}

function WorkspacePage({
  page,
  desktopServices,
  onNetwork,
  networkCenter,
  onOpenTask,
  onOpenProject,
}: WorkspaceContentProps) {
  switch (page) {
    case "studio":
      return <StudioPage openProject={onOpenProject} />;
    case "agents":
      return <AgentsPage />;
    case "monitor":
      return <MonitorPage />;
    case "tasks":
      return <TasksPage onNetwork={onNetwork} />;
    case "team":
      return <TeamPage onNetwork={onNetwork} />;
    case "network":
      return <NetworkPage center={networkCenter} onOpenTask={onOpenTask} />;
    case "hub-agents":
      return <HubAgentsPanel />;
    case "settings":
      return <SettingsPage services={desktopServices} />;
  }
}
