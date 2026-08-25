import type { ComponentType, ReactNode } from "react";
import {
  Activity,
  Bot,
  Check,
  CheckCircle2,
  ChevronLeft,
  ChevronRight,
  CircleAlert,
  Clock3,
  Copy,
  FileCode2,
  FileSpreadsheet,
  FileText,
  FolderOpen,
  Inbox as InboxIcon,
  LayoutDashboard,
  LoaderCircle,
  Monitor,
  Network,
  Paperclip,
  RefreshCw,
  Search,
  Send,
  Settings as SettingsIcon,
  Sparkles,
  UserRound,
  UsersRound,
  X,
} from "lucide-react";
import type { AgentAvailability, AgentStatus, AgentType, PageKey, TaskStatus, TeamMember } from "../types/api";

export const navigation: Array<{ key: PageKey; label: string; icon: ComponentType<{ size?: number; strokeWidth?: number }> }> = [
  { key: "overview", label: "Overview", icon: LayoutDashboard },
  { key: "inbox", label: "Inbox", icon: InboxIcon },
  { key: "sent", label: "Sent", icon: Send },
  { key: "team", label: "Team", icon: UsersRound },
  { key: "agents", label: "Agents", icon: Bot },
  { key: "settings", label: "Settings", icon: SettingsIcon },
];

export function initials(name: string) {
  return name.trim().slice(0, 1) || "?";
}

export function Avatar({ name, src, size = "medium" }: { name: string; src?: string | null; size?: "small" | "medium" | "large" }) {
  return (
    <span className={`avatar avatar-${size}`} aria-label={name}>
      {src ? <img src={src} alt="" /> : initials(name)}
    </span>
  );
}

export function StatusDot({ status, label, tone }: { status?: string; label?: string; tone?: "success" | "primary" | "warning" | "neutral" | "danger" }) {
  const resolvedTone = tone ?? (status === "online" || status === "completed" ? "success" : status === "offline" ? "neutral" : status === "failed" || status === "rejected" || status === "cancelled" ? "danger" : status === "running" ? "primary" : "warning");
  return (
    <span className={`status-inline status-${resolvedTone}`}>
      <span className="status-dot" />
      {label ?? status}
    </span>
  );
}

export function formatRelative(iso: string | null) {
  if (!iso) return "—";
  const delta = Math.max(0, Date.now() - new Date(iso).getTime());
  const minutes = Math.round(delta / 60000);
  if (minutes < 1) return "刚刚";
  if (minutes < 60) return `${minutes} 分钟前`;
  const hours = Math.round(minutes / 60);
  if (hours < 24) return `${hours} 小时前`;
  return new Intl.DateTimeFormat("zh-CN", { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", hour12: false, timeZone: "Asia/Shanghai" }).format(new Date(iso));
}

export function formatDateTime(iso: string | null) {
  if (!iso) return "—";
  return new Intl.DateTimeFormat("zh-CN", { year: "numeric", month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", hour12: false, timeZone: "Asia/Shanghai" }).format(new Date(iso));
}

export function formatFileSize(bytes: number) {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)} KB`;
  return `${(bytes / 1024 / 1024).toFixed(1)} MB`;
}

export function statusLabel(status: TaskStatus, mailbox?: "inbox" | "sent") {
  if (status === "pending_acceptance") return mailbox === "sent" ? "待对方接受" : "待处理";
  const labels: Record<TaskStatus, string> = {
    queued: "排队中",
    pending_acceptance: "待处理",
    accepted: "已接受",
    starting: "启动中",
    running: "执行中",
    waiting_input: "等待输入",
    completed: "已完成",
    rejected: "已拒绝",
    failed: "已失败",
    cancelled: "已取消",
  };
  return labels[status];
}

export function taskStatusTone(status: TaskStatus) {
  if (["completed"].includes(status)) return "success" as const;
  if (["pending_acceptance", "queued", "waiting_input"].includes(status)) return "warning" as const;
  if (["failed", "cancelled", "rejected"].includes(status)) return "danger" as const;
  return "primary" as const;
}

export function fileIcon(mimeType: string) {
  if (mimeType.includes("spreadsheet") || mimeType.includes("csv")) return FileSpreadsheet;
  if (mimeType.includes("markdown") || mimeType.includes("text")) return FileText;
  if (mimeType.includes("code") || mimeType.includes("json")) return FileCode2;
  return Paperclip;
}

export function PageHeader({ title, nodeName, nodeStatus, personName, personAvatar }: { title: string; nodeName: string; nodeStatus: string; personName: string; personAvatar?: string | null }) {
  return (
    <header className="topbar">
      <h1>{title}</h1>
      <div className="topbar-actions">
        <div className="relaya-status" aria-label="RelayA 状态">
          <StatusDot status={nodeStatus} label={nodeStatus === "online" ? "在线" : "离线"} />
          <span>{nodeName}</span>
        </div>
        <div className="profile-pill">
          <Avatar name={personName} src={personAvatar} size="small" />
          <span>{personName}</span>
          <ChevronRight size={15} className="profile-chevron" />
        </div>
      </div>
    </header>
  );
}

export function Sidebar({ activePage, onNavigate, inboxCount, nodeStatus }: { activePage: PageKey; onNavigate: (page: PageKey) => void; inboxCount?: number; nodeStatus: string }) {
  return (
    <aside className="sidebar">
      <div className="brand"><Sparkles size={28} strokeWidth={2.5} /><span>RelayA</span></div>
      <nav aria-label="Primary navigation">
        {navigation.map(({ key, label, icon: Icon }) => (
          <button className={`nav-item ${activePage === key ? "active" : ""}`} key={key} type="button" onClick={() => onNavigate(key)}>
            <Icon size={18} strokeWidth={1.8} />
            <span>{label}</span>
            {key === "inbox" && inboxCount ? <small>{inboxCount}</small> : null}
          </button>
        ))}
      </nav>
      <div className="sidebar-footer"><StatusDot status={nodeStatus} label={nodeStatus === "online" ? "本机在线" : "本机离线"} /></div>
    </aside>
  );
}

export function Panel({ children, className = "", title, action }: { children: ReactNode; className?: string; title?: string; action?: ReactNode }) {
  return (
    <section className={`panel ${className}`}>
      {(title || action) && <div className="panel-header">{title && <h2>{title}</h2>}{action}</div>}
      {children}
    </section>
  );
}

export function MetricCard({ label, value, hint, icon: Icon, tone = "primary" }: { label: string; value: number | string; hint: string; icon: ComponentType<{ size?: number; strokeWidth?: number }>; tone?: "primary" | "success" | "warning" }) {
  return (
    <article className={`metric-card metric-${tone}`}>
      <span className="metric-icon"><Icon size={23} strokeWidth={1.7} /></span>
      <div><span className="metric-label">{label}</span><strong>{value}</strong><small>{hint}</small></div>
    </article>
  );
}

export function EmptyState({ icon: Icon = CircleAlert, title, description }: { icon?: ComponentType<{ size?: number; strokeWidth?: number }>; title: string; description: string }) {
  return <div className="empty-state"><Icon size={30} strokeWidth={1.5} /><strong>{title}</strong><span>{description}</span></div>;
}

export function AgentStatusLabel({ status, availability }: { status: AgentStatus; availability: AgentAvailability }) {
  const label = status === "offline" ? "离线" : availability === "busy" ? "忙碌" : availability === "idle" ? "空闲" : "不可用";
  return <StatusDot status={status} label={label} tone={status === "offline" ? "neutral" : availability === "busy" ? "warning" : availability === "unavailable" ? "danger" : "success"} />;
}

export function Pagination({ page, totalPages, onChange }: { page: number; totalPages: number; onChange: (page: number) => void }) {
  if (totalPages <= 1) return null;
  return <div className="pagination"><button type="button" disabled={page <= 1} onClick={() => onChange(page - 1)} aria-label="上一页"><ChevronLeft size={16} /></button><span>{page} / {totalPages}</span><button type="button" disabled={page >= totalPages} onClick={() => onChange(page + 1)} aria-label="下一页"><ChevronRight size={16} /></button></div>;
}

export const icons = { Activity, Check, CheckCircle2, Clock3, Copy, FolderOpen, LoaderCircle, Monitor, Network, RefreshCw, Search, X, UserRound };

export function MemberRow({ member, selected, onSelect }: { member: TeamMember; selected: boolean; onSelect: () => void }) {
  return (
    <button type="button" className={`member-row ${selected ? "selected" : ""}`} onClick={onSelect}>
      <span className="member-name-cell"><Avatar name={member.display_name} src={member.avatar_url} size="small" /><span className="member-name"><strong>{member.display_name}</strong><small>{member.person_id}</small></span></span>
      <span><StatusDot status={member.presence_status} label={member.presence_status === "online" ? "在线" : "离线"} /></span>
      <span className="member-device">{member.current_device?.name ?? "—"}</span>
      <span className={member.latency_ms !== null && member.latency_ms > 30 ? "latency-warning" : "latency-good"}>{member.latency_ms === null ? "—" : `${member.latency_ms}ms`}</span>
      <span>{member.can_receive_tasks ? <StatusDot status="online" label="是" tone="success" /> : <StatusDot status="offline" label="否" tone="neutral" />}</span>
      <span className="member-seen">{formatDateTime(member.last_seen_at)}</span>
    </button>
  );
}
