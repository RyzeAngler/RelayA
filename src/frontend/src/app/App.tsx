import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { ComponentType, ReactNode, RefObject } from "react";
import {
  Bot,
  Check,
  CheckCircle2,
  ChevronDown,
  CircleAlert,
  Clock3,
  Copy,
  FileText,
  FolderOpen,
  Inbox as InboxIcon,
  KeyRound,
  LoaderCircle,
  Monitor,
  Network,
  RefreshCw,
  Radio,
  Search,
  Send,
  ShieldCheck,
  Sparkles,
  UserRound,
  X,
  Trash2,
} from "lucide-react";
import { desktopApi } from "../api/desktopApi";
import type {
  AgentType,
  ConnectionData,
  LocalAgent,
  LocalNode,
  OverviewData,
  PageKey,
  SettingsData,
  TaskDetail,
  TaskStatus,
  TaskSummary,
  TeamMember,
  TeamMemberDetail,
} from "../types/api";
import {
  AgentStatusLabel,
  Avatar,
  EmptyState,
  fileIcon,
  formatDateTime,
  formatFileSize,
  formatRelative,
  MemberRow,
  MetricCard,
  PageHeader,
  Pagination,
  Panel,
  Sidebar,
  StatusDot,
  statusLabel,
  taskStatusTone,
} from "./components";

const emptyLocalNode: LocalNode = {
  person: { person_id: "", display_name: "", avatar_url: null },
  device: { device_id: "", name: "" },
  relaya: { name: "RelayA", status: "offline", network_status: "disconnected", latency_ms: null },
};

const emptyOverview: OverviewData = {
  relaya: emptyLocalNode.relaya,
  task_counts: { pending_inbox: 0, running: 0, completed_today: 0, sent_today: 0, timezone: "UTC", day_started_at: new Date(0).toISOString() },
  recent_tasks: [],
  online_members: { total: 0, items: [] },
  local_agents: [],
  generated_at: new Date(0).toISOString(),
};

const emptySettings: SettingsData = {
  profile: emptyLocalNode.person,
  relaya: emptyLocalNode.relaya,
  default_agent_id: null,
  default_agent_type: null,
  storage: { data_directory: "", file_directory: "" },
  notifications: { task_received: true, task_completed: true },
  timezone: "UTC",
  last_saved_at: new Date(0).toISOString(),
  revision: 0,
};

const emptyConnection: ConnectionData = {
  enabled: false,
  key_configured: false,
  discovery_address: "—",
  peer_listen_address: "—",
  revision: 0,
  peers: [],
};

function getTaskTitle(task: TaskSummary) {
  return task.title || "未命名任务";
}

function getAgentIcon(type: AgentType) {
  return type === "codex" ? Bot : Sparkles;
}

function mergeTaskStatus(task: TaskSummary, status: string, statusGroup: string, revision: number, assignedAgentId: string | null): TaskSummary {
  return {
    ...task,
    status: status as TaskStatus,
    status_group: statusGroup as TaskSummary["status_group"],
    revision,
    updated_at: new Date().toISOString(),
    ...(assignedAgentId !== undefined ? { assigned_agent_id: assignedAgentId } : {}),
  } as TaskSummary;
}

type NoticeTone = "success" | "error" | "info";

interface Notice {
  message: string;
  tone: NoticeTone;
}

export function App() {
  const [page, setPage] = useState<PageKey>("overview");
  const [localNode, setLocalNode] = useState<LocalNode>(emptyLocalNode);
  const [overview, setOverview] = useState<OverviewData>(emptyOverview);
  const [tasks, setTasks] = useState<{ inbox: TaskSummary[]; sent: TaskSummary[] }>({ inbox: [], sent: [] });
  const [selectedTaskId, setSelectedTaskId] = useState("");
  const [taskDetail, setTaskDetail] = useState<TaskDetail | null>(null);
  const [selectedAgentId, setSelectedAgentId] = useState<string | null>(null);
  const [teamMembers, setTeamMembers] = useState<TeamMember[]>([]);
  const [teamPage, setTeamPage] = useState(1);
  const [teamTotalPages, setTeamTotalPages] = useState(1);
  const [teamQuery, setTeamQuery] = useState("");
  const [selectedMemberId, setSelectedMemberId] = useState("");
  const [teamDetail, setTeamDetail] = useState<TeamMemberDetail | null>(null);
  const [agents, setAgents] = useState<LocalAgent[]>([]);
  const [settings, setSettings] = useState<SettingsData>(emptySettings);
  const [connection, setConnection] = useState<ConnectionData>(emptyConnection);
  const [connectionKey, setConnectionKey] = useState("");
  const [busyAction, setBusyAction] = useState<string | null>(null);
  const [notice, setNotice] = useState<Notice | null>(null);
  const [apiOffline, setApiOffline] = useState(false);
  const avatarInput = useRef<HTMLInputElement>(null);

  const mailbox = page === "sent" ? "sent" : "inbox";
  const visibleTasks = tasks[mailbox];

  const showNotice = useCallback((message: string, tone: NoticeTone = "success") => {
    setNotice({ message, tone });
    window.setTimeout(() => setNotice(null), 3600);
  }, []);

  const loadOverview = useCallback(async () => {
    const [nodeResult, overviewResult] = await Promise.allSettled([desktopApi.getLocalNode(), desktopApi.getOverview({ recentTaskLimit: 5, onlineMemberLimit: 6 })]);
    if (nodeResult.status === "fulfilled") setLocalNode(nodeResult.value);
    if (overviewResult.status === "fulfilled") setOverview(overviewResult.value);
    if (nodeResult.status === "fulfilled" || overviewResult.status === "fulfilled") setApiOffline(false);
    if (nodeResult.status === "rejected" && overviewResult.status === "rejected") setApiOffline(true);
  }, []);

  useEffect(() => {
    void loadOverview();
    const unsubscribe = desktopApi.subscribe(
      (event) => {
        void loadOverview();
        if (event.resource_type === "peer" || event.type.startsWith("peer.")) {
          void desktopApi.getConnection().then(setConnection).catch(() => undefined);
          if (page === "team") {
            void desktopApi.listTeamMembers({ query: teamQuery, page: teamPage, pageSize: 20 }).then((data) => {
              setTeamMembers(data.items);
              setTeamTotalPages(data.pagination.total_pages);
            }).catch(() => undefined);
          }
        }
        if (page === "inbox" || page === "sent") {
          void desktopApi.listTasks(page).then((data) => setTasks((current) => ({ ...current, [page]: data.items }))).catch(() => undefined);
        }
      },
      () => {
        setApiOffline(true);
        void loadOverview();
      },
    );
    return unsubscribe;
  }, [loadOverview, page, teamPage, teamQuery]);

  useEffect(() => {
    if (page !== "inbox" && page !== "sent") return;
    void desktopApi.listTasks(page, 1, 20)
      .then((data) => setTasks((current) => ({ ...current, [page]: data.items })))
      .catch(() => setApiOffline(true));
  }, [page]);

  useEffect(() => {
    const nextTask = visibleTasks[0];
    if (!nextTask) {
      setSelectedTaskId("");
      setTaskDetail(null);
      return;
    }
    if (!visibleTasks.some((task) => task.task_id === selectedTaskId)) setSelectedTaskId(nextTask.task_id);
  }, [mailbox, selectedTaskId, visibleTasks]);

  useEffect(() => {
    if (!selectedTaskId || (page !== "inbox" && page !== "sent")) return;
    setTaskDetail(null);
    void desktopApi.getTask(selectedTaskId, page === "inbox")
      .then((detail) => {
        setTaskDetail(detail);
        const selectable = detail.eligible_agents?.find((agent) => agent.selectable);
        setSelectedAgentId(selectable?.agent_id ?? null);
      })
      .catch(() => setApiOffline(true));
  }, [page, selectedTaskId]);

  useEffect(() => {
    if (page !== "team") return;
    void desktopApi.listTeamMembers({ query: teamQuery, page: teamPage, pageSize: 20 })
      .then((data) => {
        setTeamMembers(data.items);
        setTeamTotalPages(data.pagination.total_pages);
        setSelectedMemberId((current) => data.items.some((member) => member.person_id === current) ? current : (data.items[0]?.person_id ?? ""));
      })
      .catch(() => {
        setApiOffline(true);
        setTeamMembers([]);
        setTeamTotalPages(1);
      });
  }, [page, teamPage, teamQuery]);

  useEffect(() => {
    if (!selectedMemberId || page !== "team") return;
    setTeamDetail(null);
    void desktopApi.getTeamMember(selectedMemberId).then(setTeamDetail).catch(() => setApiOffline(true));
  }, [page, selectedMemberId]);

  useEffect(() => {
    if (page !== "agents") return;
    void desktopApi.listAgents().then((data) => setAgents(data.items)).catch(() => setApiOffline(true));
  }, [page]);

  useEffect(() => {
    if (page !== "settings") return;
    void Promise.all([desktopApi.getSettings(), desktopApi.listAgents(), desktopApi.getConnection()]).then(([nextSettings, nextAgents, nextConnection]) => { setSettings(nextSettings); setAgents(nextAgents.items); setConnection(nextConnection); }).catch(() => setApiOffline(true));
  }, [page]);

  const currentPageTitle = useMemo(() => {
    const titles: Record<PageKey, string> = { overview: "Overview", inbox: "收件箱", sent: "我发出的", team: "团队", agents: "Agents", settings: "设置" };
    return titles[page];
  }, [page]);

  const handleDecision = async (decision: "accepted" | "rejected") => {
    if (!taskDetail) return;
    if (decision === "accepted" && !selectedAgentId) {
      showNotice("请选择一个可用的本机 Agent", "info");
      return;
    }
    setBusyAction(decision);
    const payload = decision === "accepted" ? { status: "accepted" as const, assigned_agent_id: selectedAgentId as string } : { status: "rejected" as const };
    try {
      const result = await desktopApi.decideTask(taskDetail.task_id, payload, taskDetail.revision);
      const nextDetail: TaskDetail = { ...taskDetail, status: result.status as TaskStatus, status_group: result.status_group as TaskDetail["status_group"], assigned_agent_id: result.assigned_agent_id, revision: result.revision, permissions: { can_accept: false, can_reject: false } };
      setTaskDetail(nextDetail);
      setTasks((current) => ({ ...current, inbox: current.inbox.map((task) => task.task_id === taskDetail.task_id ? mergeTaskStatus(task, result.status, result.status_group, result.revision, result.assigned_agent_id) : task) }));
      showNotice(decision === "accepted" ? "任务已接受，正在启动 Agent" : "任务已拒绝");
    } catch {
      setApiOffline(true);
      showNotice(decision === "accepted" ? "接受任务失败，请检查 RelayA 连接" : "拒绝任务失败，请检查 RelayA 连接", "error");
    } finally {
      setBusyAction(null);
    }
  };

  const handleAgentDetection = async () => {
    setBusyAction("detect");
    try {
      const result = await desktopApi.detectAgents();
      if (result.status === "failed") {
        showNotice("Agent 检测失败，请检查 RelayA 连接", "error");
      } else if (result.status === "completed") {
        const unavailableCount = result.results.filter((item) => !item.detected).length;
        showNotice(unavailableCount ? `Agent 检测完成，${unavailableCount} 个 Agent 不可用` : "Agent 检测完成", unavailableCount ? "info" : "success");
      } else {
        showNotice("Agent 检测已提交", "info");
      }
      const latest = await desktopApi.listAgents();
      setAgents(latest.items);
    } catch {
      setApiOffline(true);
      showNotice("Agent 检测失败，请检查 RelayA 连接", "error");
    } finally {
      setBusyAction(null);
    }
  };

  const handleSaveSettings = async () => {
    setBusyAction("settings");
    try {
      const result = await desktopApi.updateSettings({ profile: { display_name: settings.profile.display_name }, ...(settings.default_agent_id ? { default_agent_id: settings.default_agent_id } : {}), storage: settings.storage, notifications: settings.notifications }, settings.revision);
      setSettings(result.settings);
      showNotice(result.restart_required ? "设置已保存，目录变更将在重启后生效" : "设置已保存");
    } catch {
      setApiOffline(true);
      showNotice("设置保存失败，请检查输入和 RelayA 连接", "error");
    } finally {
      setBusyAction(null);
    }
  };

  const handleSaveConnection = async () => {
    if (!connectionKey.trim()) {
      showNotice("请输入局域网连接口令", "info");
      return;
    }
    setBusyAction("connection");
    try {
      const next = await desktopApi.updateConnectionKey(connectionKey);
      setConnection(next);
      setConnectionKey("");
      showNotice("局域网连接口令已更新，正在发现节点");
    } catch {
      showNotice("口令更新失败，请检查 RelayA 连接", "error");
    } finally {
      setBusyAction(null);
    }
  };

  const handleClearConnection = async () => {
    setBusyAction("connection-clear");
    try {
      const next = await desktopApi.clearConnectionKey();
      setConnection(next);
      setConnectionKey("");
      showNotice("已停止局域网发现");
    } catch {
      showNotice("清除口令失败，请检查 RelayA 连接", "error");
    } finally {
      setBusyAction(null);
    }
  };

  const handleAvatarChange = async (file: File | undefined) => {
    if (!file) return;
    try {
      const result = await desktopApi.uploadAvatar(file);
      setSettings((current) => ({ ...current, profile: { ...current.profile, avatar_url: result.avatar_url } }));
      showNotice("头像已更新");
    } catch {
      setApiOffline(true);
      showNotice("头像上传失败", "error");
    }
  };

  const handleAgentRefresh = async () => {
    try {
      const data = await desktopApi.listAgents();
      setAgents(data.items);
      showNotice("Agent 状态已刷新");
    } catch {
      setApiOffline(true);
      showNotice("Agent 状态刷新失败，请检查 RelayA 连接", "error");
    }
  };

  const renderPage = () => {
    if (page === "overview") return <OverviewPage overview={overview} onNavigate={setPage} />;
    if (page === "team") return <TeamPage members={teamMembers} selectedMemberId={selectedMemberId} detail={teamDetail} query={teamQuery} page={teamPage} totalPages={teamTotalPages} onQueryChange={(value) => { setTeamQuery(value); setTeamPage(1); }} onPageChange={setTeamPage} onSelect={setSelectedMemberId} onCopy={(value) => { void navigator.clipboard?.writeText(value); showNotice("Person ID 已复制"); }} />;
    if (page === "agents") return <AgentsPage agents={agents} busyAction={busyAction} onDetect={handleAgentDetection} onRefresh={handleAgentRefresh} onSetDefault={(agentId) => { setSettings((current) => ({ ...current, default_agent_id: agentId, default_agent_type: agents.find((agent) => agent.agent_id === agentId)?.agent_type ?? current.default_agent_type })); showNotice("默认 Agent 已更新，点击设置可保存"); }} />;
    if (page === "settings") return <SettingsPage settings={settings} agents={agents} connection={connection} connectionKey={connectionKey} busyAction={busyAction} avatarInput={avatarInput} onChange={setSettings} onConnectionKeyChange={setConnectionKey} onAvatarChange={handleAvatarChange} onSave={handleSaveSettings} onSaveConnection={handleSaveConnection} onClearConnection={handleClearConnection} />;
    return <TasksPage mailbox={mailbox} tasks={visibleTasks} selectedTaskId={selectedTaskId} detail={taskDetail} selectedAgentId={selectedAgentId} busyAction={busyAction} onSelect={setSelectedTaskId} onAgentSelect={setSelectedAgentId} onDecision={handleDecision} />;
  };

  return (
    <main className="app-shell">
      <Sidebar activePage={page} onNavigate={setPage} inboxCount={overview.task_counts.pending_inbox} nodeStatus={localNode.relaya.status} />
      <section className="content">
        <PageHeader title={currentPageTitle} nodeName={localNode.relaya.name} nodeStatus={localNode.relaya.status} personName={localNode.person.display_name} personAvatar={localNode.person.avatar_url} />
        {apiOffline && <div className="offline-note"><CircleAlert size={14} />RelayA 接口暂不可用；连接恢复后页面会重新加载实时数据。</div>}
        <div className={`page-content page-${page}`}>{renderPage()}</div>
      </section>
      {notice && <div className={`toast toast-${notice.tone}`}>
        {notice.tone === "error" ? <CircleAlert size={16} /> : <CheckCircle2 size={16} />}
        {notice.message}
        <button type="button" onClick={() => setNotice(null)} aria-label="关闭提示"><X size={14} /></button>
      </div>}
    </main>
  );
}

function OverviewPage({ overview, onNavigate }: { overview: OverviewData; onNavigate: (page: PageKey) => void }) {
  return (
    <div className="page-stack">
      <Panel className="relaya-hero"><div className="relaya-hero-icon"><Sparkles size={38} strokeWidth={2} /></div><div><p className="eyebrow">本机节点</p><h2>{overview.relaya.name}</h2><StatusDot status={overview.relaya.status} label={overview.relaya.status === "online" ? "在线" : "离线"} /><span className="hero-latency">网络延迟 {overview.relaya.latency_ms ?? "—"}ms</span></div><div className="hero-connection"><Network size={18} /><span>{overview.relaya.network_status === "connected" ? "网络连接正常" : "网络连接异常"}</span></div></Panel>
      <div className="metrics-grid"><MetricCard label="待处理收件" value={overview.task_counts.pending_inbox} hint="需要你的处理" icon={InboxIcon} tone="warning" /><MetricCard label="执行中" value={overview.task_counts.running} hint="正在运行的任务" icon={LoaderCircle} tone="primary" /><MetricCard label="已完成" value={overview.task_counts.completed_today} hint="今日已完成" icon={CheckCircle2} tone="success" /><MetricCard label="发出的任务" value={overview.task_counts.sent_today} hint="今日已发出" icon={Send} tone="warning" /></div>
      <div className="overview-grid"><Panel title="最近任务" action={<button className="text-button" type="button" onClick={() => onNavigate("inbox")}>查看收件箱 →</button>}><div className="task-table task-table-overview"><div className="task-table-head"><span>任务</span><span>发送人 → 接收人</span><span>状态</span><span>更新时间</span></div>{overview.recent_tasks.length ? overview.recent_tasks.map((task) => <div className="task-table-row" key={task.task_id}><span className="task-name"><span className="task-file-icon"><FileText size={15} /></span><span><strong>{getTaskTitle(task)}</strong><small>{task.task_id}</small></span></span><span>{task.sender.display_name} <b className="arrow">→</b> {task.recipient.display_name}</span><StatusDot status={task.status} label={statusLabel(task.status)} tone={taskStatusTone(task.status)} /><span className="muted">{formatRelative(task.updated_at)}</span></div>) : <div className="overview-task-empty"><EmptyState title="暂无最近任务" description="收到或发出的任务会显示在这里" /></div>}</div></Panel><div className="overview-side"><Panel title="在线团队" action={<button className="text-button" type="button" onClick={() => onNavigate("team")}>查看全部 →</button>}><div className="online-summary"><strong>{overview.online_members.total}</strong><StatusDot status="online" label="在线" /><div className="avatar-stack">{overview.online_members.items.map((member) => <Avatar key={member.person_id} name={member.display_name} src={member.avatar_url} size="small" />)}<span className="avatar-more">+{Math.max(0, overview.online_members.total - overview.online_members.items.length)}</span></div></div></Panel><Panel title="本机 Agent" action={<button className="text-button" type="button" onClick={() => onNavigate("agents")}>查看全部 →</button>}><div className="agent-summary-list">{overview.local_agents.map((agent) => <div className="agent-summary" key={agent.agent_id}><span className={`agent-icon agent-${agent.agent_type}`}><AgentIcon type={agent.agent_type} /></span><strong>{agent.display_name}</strong><AgentStatusLabel status={agent.status} availability={agent.availability} /><span className="muted">{agent.probe_latency_ms}ms</span></div>)}</div></Panel></div></div>
    </div>
  );
}

function AgentIcon({ type }: { type: AgentType }) {
  const Icon = getAgentIcon(type);
  return <Icon size={20} strokeWidth={1.8} />;
}

function TeamPage({ members, selectedMemberId, detail, query, page, totalPages, onQueryChange, onPageChange, onSelect, onCopy }: { members: TeamMember[]; selectedMemberId: string; detail: TeamMemberDetail | null; query: string; page: number; totalPages: number; onQueryChange: (value: string) => void; onPageChange: (page: number) => void; onSelect: (id: string) => void; onCopy: (value: string) => void }) {
  return (
    <div className="split-layout team-layout">
      <Panel className="team-list-panel">
        <div className="search-row">
          <div className="search-field">
            <Search size={17} />
            <input value={query} onChange={(event) => onQueryChange(event.target.value)} placeholder="搜索成员（姓名 / 设备名 / ID）" />
          </div>
        </div>
        <div className="member-table-head">
          <span>姓名</span><span>在线状态</span><span>当前设备</span><span>连接延迟</span><span>是否可接收任务</span><span>最后在线</span>
        </div>
        <div className="member-list">{members.map((member) => <MemberRow key={member.person_id} member={member} selected={selectedMemberId === member.person_id} onSelect={() => onSelect(member.person_id)} />)}</div>
        <div className="list-footer"><span>共 {members.length} 名成员</span><Pagination page={page} totalPages={totalPages} onChange={onPageChange} /></div>
      </Panel>
      <Panel className="member-detail-panel">
        {detail ? <>
          <div className="member-detail-heading">
            <Avatar name={detail.display_name} src={detail.avatar_url} size="large" />
            <div><h2>{detail.display_name}</h2><span className="muted">{detail.person_id}</span></div>
          </div>
          <div className="detail-divider" />
          <div className="detail-list">
            <DetailLine label="当前设备" value={detail.current_device?.name ?? "—"} icon={Monitor} />
            <DetailLine label="在线状态" value={<StatusDot status={detail.presence_status} label={detail.presence_status === "online" ? "在线" : "离线"} />} icon={Network} />
            <DetailLine label="连接延迟" value={detail.latency_ms === null ? "—" : `${detail.latency_ms}ms`} icon={Network} />
            <DetailLine label="是否可接收任务" value={detail.can_receive_tasks ? <StatusDot status="online" label="是" /> : <StatusDot status="offline" label="否" tone="neutral" />} icon={ShieldCheck} />
            <DetailLine label="最后在线" value={formatDateTime(detail.last_seen_at)} icon={Clock3} />
          </div>
          <div className="person-id-box"><span>身份标识</span><div><code>{detail.person_id}</code><button type="button" onClick={() => onCopy(detail.person_id)} aria-label="复制 Person ID"><Copy size={15} /></button></div></div>
          <div className="relation-box"><span className="muted">关系</span><div className="relation-node"><UserRound size={16} />{detail.display_name}</div><div className="relation-line" /><div className="relation-node"><Monitor size={16} />{detail.current_device?.name ?? "无在线设备"}</div></div>
        </> : <EmptyState title="选择一个成员" description="查看成员设备和接收状态" />}
      </Panel>
    </div>
  );
}

function DetailLine({ label, value, icon: Icon }: { label: string; value: ReactNode; icon: ComponentType<{ size?: number; strokeWidth?: number }> }) {
  return <div className="detail-line"><span className="detail-line-label"><Icon size={15} />{label}</span><strong>{value}</strong></div>;
}

function TasksPage({ mailbox, tasks, selectedTaskId, detail, selectedAgentId, busyAction, onSelect, onAgentSelect, onDecision }: { mailbox: "inbox" | "sent"; tasks: TaskSummary[]; selectedTaskId: string; detail: TaskDetail | null; selectedAgentId: string | null; busyAction: string | null; onSelect: (id: string) => void; onAgentSelect: (id: string) => void; onDecision: (decision: "accepted" | "rejected") => void }) {
  return <div className="split-layout task-layout"><Panel className="task-list-panel"><div className="task-list-head"><span>任务标题</span><span>{mailbox === "inbox" ? "发送人" : "接收人"}</span><span>{mailbox === "inbox" ? "接收时间" : "创建时间"}</span><span>状态</span></div><div className="task-list">{tasks.map((task) => <button type="button" key={task.task_id} className={`task-list-item ${selectedTaskId === task.task_id ? "selected" : ""}`} onClick={() => onSelect(task.task_id)}><span className="task-list-title"><span className="task-file-icon"><FileText size={15} /></span><strong>{getTaskTitle(task)}</strong></span><span>{mailbox === "inbox" ? task.sender.display_name : task.recipient.display_name}</span><span>{formatDateTime(mailbox === "inbox" ? task.received_at : task.created_at)}</span><StatusDot status={task.status} label={statusLabel(task.status, mailbox)} tone={taskStatusTone(task.status)} /></button>)}</div>{!tasks.length && <EmptyState title="暂无任务" description={mailbox === "inbox" ? "收到的任务会显示在这里" : "通过 MCP 发出的任务会显示在这里"} />}</Panel><TaskDetailPanel mailbox={mailbox} detail={detail} selectedAgentId={selectedAgentId} busyAction={busyAction} onAgentSelect={onAgentSelect} onDecision={onDecision} /></div>;
}

function TaskDetailPanel({ mailbox, detail, selectedAgentId, busyAction, onAgentSelect, onDecision }: { mailbox: "inbox" | "sent"; detail: TaskDetail | null; selectedAgentId: string | null; busyAction: string | null; onAgentSelect: (id: string) => void; onDecision: (decision: "accepted" | "rejected") => void }) {
  if (!detail) return <Panel className="task-detail-panel"><EmptyState title="选择一个任务" description="查看任务描述、输入文件和期望结果" /></Panel>;
  const canDecide = mailbox === "inbox" && detail.permissions.can_accept && detail.status === "pending_acceptance";
  return <Panel className="task-detail-panel"><div className="task-detail-header"><div><h2>{detail.payload.title}</h2><span className="task-id">{detail.task_id}</span></div><StatusDot status={detail.status} label={statusLabel(detail.status, mailbox)} tone={taskStatusTone(detail.status)} /></div><div className="task-meta"><span>{mailbox === "inbox" ? "发送人" : "接收人"}：{mailbox === "inbox" ? detail.sender.display_name : detail.recipient.display_name}</span><span>{mailbox === "inbox" ? "接收时间" : "发送时间"}：{formatDateTime(mailbox === "inbox" ? detail.received_at : detail.created_at)}</span></div><div className="detail-divider" /><div className="task-detail-scroll"><TaskSection title="任务描述"><p>{detail.payload.description}</p></TaskSection><TaskSection title="任务相关输入文件（可选）">{detail.payload.input_files.length ? <div className="file-list">{detail.payload.input_files.map((file) => { const Icon = fileIcon(file.mime_type); return <div className="file-row" key={file.file_id}><span className="file-icon"><Icon size={17} /></span><span><strong>{file.name}</strong><small>{file.mime_type.split("/").pop()?.toUpperCase()}</small></span><span className="file-size">{formatFileSize(file.size_bytes)}</span></div>; })}</div> : <span className="muted">无输入文件</span>}</TaskSection><TaskSection title="期望结果描述"><p>{detail.payload.expected_result}</p></TaskSection></div>{canDecide && <div className="decision-area"><div className="decision-actions"><button type="button" className="primary-button" disabled={busyAction !== null} onClick={() => onDecision("accepted")}>{busyAction === "accepted" ? <LoaderCircle className="spin" size={16} /> : <Check size={16} />}接受任务</button><button type="button" className="secondary-button" disabled={busyAction !== null} onClick={() => onDecision("rejected")}>{busyAction === "rejected" ? <LoaderCircle className="spin" size={16} /> : <X size={16} />}拒绝任务</button></div><p className="agent-choice-title">接受后选择本机 Agent</p><div className="agent-choice-grid">{(detail.eligible_agents ?? []).map((agent) => <button type="button" key={agent.agent_id} className={`agent-choice ${selectedAgentId === agent.agent_id ? "selected" : ""} ${!agent.selectable ? "disabled" : ""}`} disabled={!agent.selectable || busyAction !== null} onClick={() => onAgentSelect(agent.agent_id)}><span className={`agent-icon agent-${agent.agent_type}`}><AgentIcon type={agent.agent_type} /></span><span><strong>{agent.display_name}</strong><AgentStatusLabel status={agent.status} availability={agent.availability} /></span>{selectedAgentId === agent.agent_id && <CheckCircle2 className="agent-check" size={18} />}</button>)}</div></div>}</Panel>;
}

function TaskSection({ title, children }: { title: string; children: ReactNode }) {
  return <section className="task-section"><h3>{title}</h3>{children}</section>;
}

function AgentsPage({ agents, busyAction, onDetect, onRefresh, onSetDefault }: { agents: LocalAgent[]; busyAction: string | null; onDetect: () => void; onRefresh: () => void; onSetDefault: (agentId: string) => void }) {
  return <div className="page-stack"><Panel className="agents-panel"><div className="agents-actions"><button type="button" className="secondary-button" onClick={onRefresh}><RefreshCw size={16} />查看状态</button><button type="button" className="secondary-button" disabled={busyAction === "detect"} onClick={onDetect}>{busyAction === "detect" ? <LoaderCircle className="spin" size={16} /> : <RefreshCw size={16} />}重新检测</button><span className="agents-policy"><ShieldCheck size={15} />当前设备仅支持 Codex 和 Claude</span></div><div className="agent-card-list">{agents.map((agent) => <article className="agent-card" key={agent.agent_id}><span className={`agent-large-icon agent-${agent.agent_type}`}><AgentIcon type={agent.agent_type} /></span><div className="agent-card-name"><h2>{agent.display_name}</h2><span>{agent.capability_label}</span></div><div className="agent-field"><span>状态</span><AgentStatusLabel status={agent.status} availability={agent.availability} /></div><div className="agent-field"><span>当前任务</span><strong>{agent.current_task?.title ?? "无"}</strong></div><div className="agent-field"><span>最后心跳</span><strong>{formatRelative(agent.last_heartbeat_at)}</strong><small>{formatDateTime(agent.last_heartbeat_at)}</small></div><div className="agent-field agent-default-field"><span>是否默认</span>{agent.is_default ? <StatusDot status="online" label="默认 Agent" /> : <button type="button" className="link-button" onClick={() => onSetDefault(agent.agent_id)}>设为默认</button>}</div></article>)}</div></Panel></div>;
}

function SettingsPage({ settings, agents, connection, connectionKey, busyAction, avatarInput, onChange, onConnectionKeyChange, onAvatarChange, onSave, onSaveConnection, onClearConnection }: { settings: SettingsData; agents: LocalAgent[]; connection: ConnectionData; connectionKey: string; busyAction: string | null; avatarInput: RefObject<HTMLInputElement | null>; onChange: (settings: SettingsData) => void; onConnectionKeyChange: (value: string) => void; onAvatarChange: (file: File | undefined) => void; onSave: () => void; onSaveConnection: () => void; onClearConnection: () => void }) {
  const connectionStatus = connection.enabled ? "在线" : "未配置";
  return <div className="page-stack settings-stack">
    <Panel title="本机身份"><div className="settings-form"><label className="form-row"><span>显示名称</span><input value={settings.profile.display_name} onChange={(event) => onChange({ ...settings, profile: { ...settings.profile, display_name: event.target.value } })} /></label><div className="form-row"><span>头像</span><div className="avatar-editor"><Avatar name={settings.profile.display_name} src={settings.profile.avatar_url} size="medium" /><button type="button" className="secondary-button" onClick={() => avatarInput.current?.click()}>更换头像</button><input ref={avatarInput} className="visually-hidden" type="file" accept="image/png,image/jpeg,image/webp" onChange={(event) => onAvatarChange(event.target.files?.[0])} /></div></div><div className="form-row readonly-row"><span>Person ID</span><code>{settings.profile.person_id || "—"}</code></div></div></Panel>
    <Panel title="本机节点"><div className="settings-form"><div className="form-row readonly-row"><span>名称</span><strong>{settings.relaya.name}</strong></div><div className="form-row readonly-row"><span>状态</span><StatusDot status={settings.relaya.status} label={settings.relaya.status === "online" ? "在线" : "离线"} /></div><div className="form-row readonly-row"><span>监听地址</span><code>{settings.relaya.listen_address ?? "—"}</code></div><div className="form-row readonly-row"><span>网络连接状态</span><span><StatusDot status={settings.relaya.network_status} label={settings.relaya.network_status === "connected" ? "连接正常" : "连接异常"} /> <small className="muted">{settings.relaya.latency_ms ?? "—"}ms</small></span></div></div></Panel>
    <Panel title="局域网连接" action={<span className="connection-status"><StatusDot status={connection.enabled ? "online" : "offline"} label={connectionStatus} /></span>}>
      <div className="connection-panel">
        <div className="connection-summary"><div className="connection-icon"><Radio size={21} /></div><div><strong>{connection.enabled ? "已开启局域网发现" : "尚未配置局域网口令"}</strong><p>{connection.enabled ? "使用相同口令的 RelayA 会在局域网内互相发现并建立加密连接。" : "设置一个本地共享口令后，其他 RelayA 才能在局域网内发现本机。"}</p></div></div>
        <div className="connection-key-card"><div className="connection-key-heading"><span><KeyRound size={15} />连接口令</span>{connection.key_configured && <code>••••••••••••</code>}</div><div className="connection-key-input"><input type="password" value={connectionKey} onChange={(event) => onConnectionKeyChange(event.target.value)} placeholder={connection.key_configured ? "输入新口令以替换当前口令" : "输入局域网共享口令"} autoComplete="off" /><button type="button" className="primary-button" disabled={busyAction === "connection"} onClick={onSaveConnection}>{busyAction === "connection" ? <LoaderCircle className="spin" size={15} /> : <Check size={15} />}保存</button></div>{connection.key_fingerprint && <div className="connection-fingerprint"><span>口令指纹</span><code>{connection.key_fingerprint}</code></div>}</div>
        <div className="connection-endpoints"><span>发现组播：<code>{connection.discovery_address}</code></span><span>节点端口：<code>{connection.peer_listen_address || "—"}</code></span></div>
        <div className="connection-peer-heading"><span>已发现 RelayA</span><span>{connection.peers.length} 个节点</span></div>
        {connection.peers.length ? <div className="connection-peer-list">{connection.peers.map((peer) => <div className="connection-peer-row" key={peer.hub_id}><span className="peer-avatar"><Network size={17} /></span><span className="peer-main"><strong>{peer.display_name || "未命名 RelayA"}</strong><small>{peer.device_name || "未知设备"} · {peer.address}:{peer.port}</small></span><span className="peer-latency"><StatusDot status={peer.status} label={peer.status === "online" ? "在线" : "离线"} /><small>{peer.latency_ms}ms</small></span><span className="muted">{formatRelative(peer.last_seen_at)}</span></div>)}</div> : <EmptyState title="暂未发现其他 RelayA" description={connection.enabled ? "请确认其他设备使用相同口令并连接到同一局域网" : "配置口令后开始发现"} />}
        {connection.key_configured && <button type="button" className="danger-button connection-clear" disabled={busyAction === "connection-clear"} onClick={onClearConnection}>{busyAction === "connection-clear" ? <LoaderCircle className="spin" size={15} /> : <Trash2 size={15} />}清除口令并停止发现</button>}
      </div>
    </Panel>
    <Panel title="默认 Agent"><div className="settings-form"><label className="form-row"><span>默认 Agent</span><div className="select-wrap"><select value={settings.default_agent_id ?? ""} onChange={(event) => { const id = event.target.value; onChange({ ...settings, default_agent_id: id, default_agent_type: agents.find((agent) => agent.agent_id === id)?.agent_type ?? settings.default_agent_type }); }}><option value="" disabled>请选择 Agent</option>{agents.map((agent) => <option key={agent.agent_id} value={agent.agent_id}>{agent.display_name}</option>)}</select><ChevronDown size={16} /></div></label></div></Panel>
    <Panel title="数据存储"><div className="settings-form"><label className="form-row"><span>本地数据目录</span><div className="path-input"><FolderOpen size={16} /><input value={settings.storage.data_directory} onChange={(event) => onChange({ ...settings, storage: { ...settings.storage, data_directory: event.target.value } })} /></div></label><label className="form-row"><span>文件存储目录</span><div className="path-input"><FolderOpen size={16} /><input value={settings.storage.file_directory} onChange={(event) => onChange({ ...settings, storage: { ...settings.storage, file_directory: event.target.value } })} /></div></label></div></Panel>
    <Panel title="通知"><div className="settings-form"><label className="toggle-row"><span>收到新任务时通知</span><input type="checkbox" checked={settings.notifications.task_received} onChange={(event) => onChange({ ...settings, notifications: { ...settings.notifications, task_received: event.target.checked } })} /><span className="toggle" /></label><label className="toggle-row"><span>任务完成时通知</span><input type="checkbox" checked={settings.notifications.task_completed} onChange={(event) => onChange({ ...settings, notifications: { ...settings.notifications, task_completed: event.target.checked } })} /><span className="toggle" /></label></div></Panel>
    <div className="settings-footer"><button type="button" className="primary-button" disabled={busyAction === "settings" || settings.revision === 0} onClick={onSave}>{busyAction === "settings" ? <LoaderCircle className="spin" size={16} /> : <Check size={16} />}保存设置</button><span className="muted">上次保存：{settings.revision === 0 ? "—" : formatDateTime(settings.last_saved_at)}</span></div>
  </div>;
}
