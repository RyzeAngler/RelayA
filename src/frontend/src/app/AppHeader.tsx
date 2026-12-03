import { PanelLeft } from "lucide-react";
import type { ReactNode } from "react";

export function AppHeader({
  collapsed,
  toggleSidebar,
  center,
  actions,
}: {
  collapsed: boolean;
  toggleSidebar: () => void;
  center?: ReactNode;
  actions?: ReactNode;
}) {
  return (
    <header
      className={`v3-titlebar${collapsed && /Mac.*Electron/.test(navigator.userAgent) ? " native-macos" : ""}`}
    >
      <div className="v3-titlebar-left">
        <button
          className="v3-icon"
          aria-label="切换侧边栏"
          aria-expanded={!collapsed}
          aria-controls="workspace-sidebar"
          type="button"
          onClick={toggleSidebar}
        >
          <PanelLeft size={15} />
        </button>
        <div className="v3-titlebar-center">{center}</div>
      </div>
      <div className="v3-titlebar-actions">{actions}</div>
    </header>
  );
}
