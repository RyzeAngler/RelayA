import {
  Activity,
  Bot,
  FolderPlus,
  Network,
  Plus,
  Search,
  Settings,
} from "lucide-react";
import type { ReactNode } from "react";
import type { Page } from "../state/workspace";

export type ServiceIndicator = "ready" | "failed" | "connecting";

export const workspaceEntries = [
  { page: "agents", label: "智能体", icon: Bot },
  { page: "tasks", label: "跨机协作", icon: Network },
  { page: "monitor", label: "用量", icon: Activity },
  { page: "settings", label: "设置", icon: Settings },
] as const;

const serviceLabels: Record<ServiceIndicator, string> = {
  ready: "在线",
  failed: "异常",
  connecting: "连接中",
};

export function isWorkspaceEntry(page: Page, entry: Page) {
  return (
    page === entry ||
    (entry === "tasks" && ["team", "network", "hub-agents"].includes(page))
  );
}

export function WorkspaceSidebar({
  page,
  hub,
  studio,
  onNavigate,
  onNew,
  onOpen,
  onPalette,
  search,
  onSearch,
  children,
}: {
  page: Page;
  hub: ServiceIndicator;
  studio: ServiceIndicator;
  onNavigate: (page: Page) => void;
  onNew: () => void;
  onOpen: () => void;
  onPalette: () => void;
  search: string;
  onSearch: (value: string) => void;
  children: ReactNode;
}) {
  return (
    <aside
      className={`v3-sidebar${/Mac.*Electron/.test(navigator.userAgent) ? " native-macos" : ""}`}
      id="workspace-sidebar"
      aria-label="工作台侧边栏"
    >
      <div className="v3-sidebar-brand" title="Suxuan · 素弦">
        <img
          src="/suxuan-icon.png"
          alt=""
          width={20}
          height={20}
          className="v3-brand-mark"
        />
        <span className="v3-brand-name">Suxuan</span>
        <span className="v3-brand-sub">素弦</span>
      </div>
      <div className="v3-sidebar-tools">
        <button type="button" className="v3-new" onClick={onNew}>
          <Plus size={14} />
          新建会话
        </button>
        <button type="button" className="v3-nav-item v3-open" onClick={onOpen}>
          <FolderPlus size={14} />
          添加项目
        </button>
      </div>
      <div className="v3-sidebar-search">
        <Search size={13} aria-hidden />
        <input
          type="search"
          aria-label="搜索项目与会话"
          placeholder="搜索项目与会话"
          value={search}
          onChange={(event) => onSearch(event.target.value)}
        />
        <button
          type="button"
          className="v3-shortcut"
          onClick={onPalette}
          aria-label="命令面板"
        >
          ⌘K
        </button>
      </div>
      <div className="v3-sidebar-tree">{children}</div>
      <nav className="v3-secondary" aria-label="主导航">
        {workspaceEntries.map(({ page: target, label, icon: Icon }) => (
          <button
            key={target}
            type="button"
            className="v3-nav-item"
            aria-current={isWorkspaceEntry(page, target) ? "page" : undefined}
            onClick={() => onNavigate(target)}
          >
            <Icon size={15} />
            {label}
          </button>
        ))}
      </nav>
      <div className="v3-services" aria-label="本机服务状态">
        <span data-status={studio}>Studio {serviceLabels[studio]}</span>
        <span data-status={hub}>Hub {serviceLabels[hub]}</span>
      </div>
    </aside>
  );
}
