import { motion } from "motion/react";
import type { ReactNode } from "react";
import { useAppearance, useResolvedAppearance } from "../state/appearance";
import type { Page } from "../state/workspace";
import { WorkspaceIcon } from "./WorkspaceIcon";

export const workspaceEntries = [
  { page: "tasks", label: "任务", title: "跨机协作 · 任务", tip: "跨机任务" },
  {
    page: "team",
    label: "组织",
    title: "跨机协作 · 组织成员",
    tip: "组织成员",
  },
  {
    page: "network",
    label: "协作图谱",
    title: "跨机协作 · 协作图谱",
    tip: "协作图谱",
  },
  {
    page: "agents",
    label: "智能体",
    title: "本机智能体 CLI",
    tip: "本机智能体 CLI",
  },
  { page: "monitor", label: "用量", title: "用量监控", tip: "用量监控" },
  { page: "settings", label: "设置", title: "设置", tip: "设置" },
] as const;

export function WorkspaceRail({
  page,
  hub,
  onNavigate,
  onSwitch,
}: {
  page: Page;
  hub: boolean;
  onNavigate: (page: Page) => void;
  onSwitch: () => void;
}) {
  const appearance = useResolvedAppearance();
  const setAppearance = useAppearance((s) => s.setAppearance);
  const switchLabel =
    page === "agents" || page === "monitor" || page === "settings"
      ? hub
        ? "返回跨机协作"
        : "返回本机工作台"
      : hub
        ? "切换至本机工作台"
        : "切换至跨机协作";
  const button = ({
    page: target,
    label,
    tip,
  }: (typeof workspaceEntries)[number]) => (
    <button
      key={target}
      type="button"
      className={`rail-icon-btn has-tip${page === target ? " active" : ""}`}
      aria-label={label}
      data-tip={tip}
      aria-current={page === target ? "page" : undefined}
      onClick={() => onNavigate(target)}
    >
      <WorkspaceIcon name={target} />
    </button>
  );
  return (
    <nav
      className="left-rail workspace-rail"
      aria-label={hub ? "跨机协作导航" : "本机工作台导航"}
    >
      <div className="rail-group">
        <button
          type="button"
          className={`suxuan-switch workspace-switch has-tip${hub ? " is-hub" : ""}`}
          aria-label={switchLabel}
          data-tip={switchLabel}
          aria-pressed={hub}
          onClick={onSwitch}
        >
          <svg
            viewBox="0 0 24 24"
            width={hub ? 20 : 18}
            height={hub ? 20 : 18}
            fill="currentColor"
            aria-hidden="true"
          >
            <text
              x={hub ? 3.5 : 5}
              y={hub ? 18 : 18.5}
              fontFamily="Georgia, serif"
              fontStyle="italic"
              fontWeight="700"
              fontSize={hub ? 16 : 18}
            >
              S
            </text>
            {hub ? (
              <>
                <circle cx="18.5" cy="6.5" r="2.1" />
                <circle cx="18.5" cy="17.5" r="2.1" opacity=".75" />
                <path
                  d="M18.5 8.6v6.8"
                  stroke="currentColor"
                  strokeWidth="1.4"
                  strokeLinecap="round"
                />
              </>
            ) : (
              <circle cx="17.5" cy="17.5" r="1.4" opacity=".55" />
            )}
          </svg>
        </button>
        <div className="rail-divider" />
        {workspaceEntries
          .filter(
            ({ page: dest }) =>
              dest === "agents" ||
              (hub
                ? ["tasks", "team", "network"].includes(dest)
                : dest === "monitor"),
          )
          .map(button)}
      </div>
      <div className="rail-group">
        <button
          type="button"
          className="rail-icon-btn has-tip"
          aria-label={appearance === "dark" ? "切换浅色主题" : "切换深色主题"}
          data-tip="切换深色 / 浅色外观"
          onClick={() =>
            setAppearance(appearance === "dark" ? "light" : "dark")
          }
        >
          <WorkspaceIcon name="appearance" />
        </button>
        {workspaceEntries
          .filter((entry) => entry.page === "settings")
          .map(button)}
      </div>
    </nav>
  );
}

export function WorkspaceSidebar({
  onNew,
  onOpen,
  children,
}: {
  onNew: () => void;
  onOpen: () => void;
  children: ReactNode;
}) {
  return (
    <motion.aside
      initial={{ x: -8, opacity: 0 }}
      animate={{ x: 0, opacity: 1 }}
      exit={{ x: -8, opacity: 0 }}
      className="proj-pane"
      id="workspace-sidebar"
      aria-label="项目与会话"
    >
      <div className="proj-actions">
        <button
          type="button"
          className="btn-primary"
          onClick={onNew}
          aria-label="新建会话"
        >
          + 新建会话
        </button>
        <button type="button" className="btn-secondary" onClick={onOpen}>
          添加项目
        </button>
      </div>
      <div className="proj-list v3-sidebar-tree">{children}</div>
    </motion.aside>
  );
}
