import type { ReactNode } from "react";
import { WorkspaceIcon } from "./WorkspaceIcon";

export function AppHeader({
  collapsed,
  toggleSidebar,
  center,
  actions,
}: {
  collapsed: boolean;
  toggleSidebar?: () => void;
  center?: ReactNode;
  actions?: ReactNode;
}) {
  return (
    <header
      className={`top-frame${/Mac.*Electron/.test(navigator.userAgent) ? " native-macos" : ""}`}
    >
      <div className="top-left">
        <div className="traffic-lights" aria-hidden="true">
          <span className="tl r" />
          <span className="tl y" />
          <span className="tl g" />
        </div>
        {toggleSidebar && (
          <button
            className="top-icon-btn has-tip tip-bottom"
            data-tip="折叠 / 展开项目栏"
            type="button"
            aria-label="切换侧边栏"
            aria-expanded={!collapsed}
            aria-controls="workspace-sidebar"
            onClick={toggleSidebar}
          >
            <WorkspaceIcon name="sidebar" />
          </button>
        )}
      </div>
      <div className="top-center">{center}</div>
      <div className="top-right" id="studio-header-tools">
        {actions}
      </div>
    </header>
  );
}
