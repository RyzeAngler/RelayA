import { useEffect, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ArrowLeft,
  Bell,
  ChevronDown,
  Database,
  FolderOpen,
} from "lucide-react";
import { toast } from "sonner";
import { desktopApi } from "../../api/desktopApi";
import { queries } from "../../api/queries";
import {
  Avatar,
  Button,
  Confirm,
  CopyButton,
  IconButton,
  Loading,
  QueryError,
  Section,
} from "../../components/ui";
import { formatDate, formatShortId } from "../../lib/format";
import { useWorkspace, type Page } from "../../state/workspace";
import type { SettingsData } from "../../types/api";
import { ConnectionSettings } from "./ConnectionSettings";

function toEditableSettings(settings: SettingsData) {
  return {
    name: settings.profile.display_name,
    agentId: settings.default_agent_id ?? "",
    dataDirectory: settings.storage.data_directory,
    fileDirectory: settings.storage.file_directory,
    received: settings.notifications.task_received,
    completed: settings.notifications.task_completed,
  };
}
export function SettingsPage({
  onNavigate,
}: {
  onNavigate: (page: Page) => void;
}) {
  const settings = useQuery(queries.settings());
  return (
    <div className="page settings-page">
      <header className="page-heading">
        <div className="heading-group">
          <IconButton label="返回任务" onClick={() => onNavigate("tasks")}>
            <ArrowLeft />
          </IconButton>
          <h1>设置</h1>
        </div>
      </header>
      {settings.isError && (
        <QueryError
          error={settings.error}
          retry={() => void settings.refetch()}
        />
      )}
      {settings.data ? (
        <SettingsEditor settings={settings.data} />
      ) : (
        settings.isPending && <Loading />
      )}
    </div>
  );
}

function SettingsEditor({ settings }: { settings: SettingsData }) {
  const client = useQueryClient();
  const agents = useQuery(queries.agents());
  const [base, setBase] = useState(settings);
  const [draft, setDraft] = useState(() => toEditableSettings(settings));
  const [isConnectionDirty, setIsConnectionDirty] = useState(false);
  const [isDiscardDialogOpen, setIsDiscardDialogOpen] = useState(false);
  const avatarInput = useRef<HTMLInputElement>(null);
  const setDirty = useWorkspace((state) => state.setSettingsDirty);
  const isDirty =
    JSON.stringify(draft) !== JSON.stringify(toEditableSettings(base));
  useEffect(() => {
    if (!isDirty && settings.revision !== base.revision) {
      setBase(settings);
      setDraft(toEditableSettings(settings));
    }
  }, [settings, base.revision, isDirty]);
  useEffect(() => {
    setDirty(isDirty || isConnectionDirty);
    return () => setDirty(false);
  }, [isDirty, isConnectionDirty, setDirty]);
  const update = <K extends keyof typeof draft>(
    key: K,
    value: (typeof draft)[K],
  ) => setDraft((current) => ({ ...current, [key]: value }));
  const save = useMutation({
    mutationFn: () =>
      desktopApi.updateSettings(
        {
          profile: { display_name: draft.name.trim() },
          ...(draft.agentId ? { default_agent_id: draft.agentId } : {}),
          storage: {
            data_directory: draft.dataDirectory.trim(),
            file_directory: draft.fileDirectory.trim(),
          },
          notifications: {
            task_received: draft.received,
            task_completed: draft.completed,
          },
        },
        base.revision,
      ),
    onSuccess: (result) => {
      setBase(result.settings);
      setDraft(toEditableSettings(result.settings));
      client.setQueryData(queries.settings().queryKey, result.settings);
      void client.invalidateQueries({ queryKey: ["node"] });
      void client.invalidateQueries({ queryKey: ["agents"] });
      toast.success(
        result.restart_required
          ? "已保存，目录变更将在重启后生效"
          : "设置已保存",
      );
    },
  });
  const reload = useMutation({
    mutationFn: () => desktopApi.getSettings(),
    onSuccess: (value) => {
      client.setQueryData(queries.settings().queryKey, value);
      setBase(value);
      setDraft(toEditableSettings(value));
      setIsDiscardDialogOpen(false);
      save.reset();
    },
  });
  const avatar = useMutation({
    mutationFn: async (file: File) => {
      if (
        !["image/png", "image/jpeg", "image/webp"].includes(file.type) ||
        file.size > 5 * 1024 * 1024
      )
        throw new Error("请选择不超过 5 MB 的 PNG、JPEG 或 WebP 图片");
      return desktopApi.uploadAvatar(file);
    },
    onSuccess: () => {
      void client.invalidateQueries({ queryKey: ["settings"] });
      void client.invalidateQueries({ queryKey: ["node"] });
      toast.success("头像已更新");
    },
  });
  return (
    <form
      className="settings-stack"
      onSubmit={(event) => {
        event.preventDefault();
        if (isDirty && !save.isPending) save.mutate();
      }}
    >
      <section className="surface profile-settings">
        <div className="avatar-editor">
          <Avatar
            name={draft.name}
            src={settings.profile.avatar_url}
            size="large"
          />
          <Button
            busy={avatar.isPending}
            onClick={() => avatarInput.current?.click()}
          >
            更换头像
          </Button>
          <input
            ref={avatarInput}
            type="file"
            className="visually-hidden"
            accept="image/png,image/jpeg,image/webp"
            aria-label="上传头像"
            onChange={(event) => {
              const file = event.target.files?.[0];
              if (file) avatar.mutate(file);
              event.target.value = "";
            }}
          />
        </div>
        <label className="field">
          <span>显示名称</span>
          <input
            required
            maxLength={80}
            value={draft.name}
            onChange={(event) => update("name", event.target.value)}
            disabled={save.isPending}
          />
        </label>
        <div className="profile-id">
          <span className="muted">成员 ID</span>
          <code>{formatShortId(settings.profile.person_id)}</code>
          <CopyButton value={settings.profile.person_id} />
        </div>
      </section>
      <ConnectionSettings onDirtyChange={setIsConnectionDirty} />
      <div className="settings-columns">
        <Section
          title="执行与存储"
          icon={<Database />}
          className="storage-settings"
        >
          <div className="settings-fields">
            <label className="field horizontal">
              <span>默认智能体</span>
              <div className="select-shell inset">
                <select
                  value={draft.agentId}
                  onChange={(event) => update("agentId", event.target.value)}
                  disabled={save.isPending || agents.isPending}
                >
                  <option value="" disabled>
                    选择智能体
                  </option>
                  {draft.agentId &&
                    !agents.data?.items.some(
                      (agent) => agent.agent_id === draft.agentId,
                    ) && <option value={draft.agentId}>当前默认智能体</option>}
                  {agents.data?.items.map((agent) => (
                    <option key={agent.agent_id} value={agent.agent_id}>
                      {agent.display_name}
                    </option>
                  ))}
                </select>
                <ChevronDown size={15} />
              </div>
            </label>
            {agents.isError && (
              <QueryError
                error={agents.error}
                retry={() => void agents.refetch()}
              />
            )}
            {(["dataDirectory", "fileDirectory"] as const).map((key) => (
              <label className="field horizontal" key={key}>
                <span>{key === "dataDirectory" ? "数据目录" : "文件目录"}</span>
                <div className="directory-control inset">
                  <FolderOpen size={17} />
                  <input
                    value={draft[key]}
                    required
                    disabled={save.isPending}
                    onChange={(event) => update(key, event.target.value)}
                  />
                </div>
              </label>
            ))}
          </div>
        </Section>
        <Section title="通知" icon={<Bell />} className="notification-settings">
          <div className="notification-fields">
            {(["received", "completed"] as const).map((key) => (
              <label className="switch-row" key={key}>
                <span>{key === "received" ? "收到新任务" : "任务完成"}</span>
                <input
                  type="checkbox"
                  role="switch"
                  checked={draft[key]}
                  disabled={save.isPending}
                  onChange={(event) => update(key, event.target.checked)}
                />
                <span className="switch-track" aria-hidden="true">
                  <span />
                </span>
              </label>
            ))}
          </div>
        </Section>
      </div>
      <footer className="settings-footer">
        <span className="muted saved-at">
          {isDirty
            ? "有未保存的更改"
            : `上次保存 ${formatDate(settings.last_saved_at)}`}
        </span>
        <div className="button-row">
          <Button
            disabled={!isDirty || save.isPending}
            onClick={() => setIsDiscardDialogOpen(true)}
          >
            取消
          </Button>
          {save.isError && (
            <Button onClick={() => setIsDiscardDialogOpen(true)}>
              载入最新设置
            </Button>
          )}
          <Button
            type="submit"
            variant="primary"
            busy={save.isPending}
            disabled={
              !isDirty ||
              !draft.name.trim() ||
              !draft.dataDirectory.trim() ||
              !draft.fileDirectory.trim()
            }
          >
            保存设置
          </Button>
        </div>
      </footer>
      <details className="technical-details node-info">
        <summary>本机节点</summary>
        <dl className="metadata">
          <div>
            <dt>名称</dt>
            <dd>{settings.relaya.name}</dd>
          </div>
          <div>
            <dt>版本</dt>
            <dd>{settings.relaya.app_version || "—"}</dd>
          </div>
          <div>
            <dt>监听地址</dt>
            <dd>{settings.relaya.listen_address || "—"}</dd>
          </div>
          <div>
            <dt>时区</dt>
            <dd>{settings.timezone}</dd>
          </div>
        </dl>
      </details>
      <Confirm
        open={isDiscardDialogOpen}
        title="放弃未保存的设置？"
        description="将重新载入服务器上已保存的设置。"
        confirmLabel="放弃更改"
        onClose={() => setIsDiscardDialogOpen(false)}
        busy={reload.isPending}
        onConfirm={() => reload.mutate()}
      />
    </form>
  );
}
