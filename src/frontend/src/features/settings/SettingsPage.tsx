import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { desktopApi } from "../../api/desktopApi";
import { queries } from "../../api/queries";
import type { DesktopServices } from "../../api/useDesktopServices";
import { Confirm, Loading, QueryError } from "../../components/ui";
import { getDesktopBridge } from "../../lib/desktopBridge";
import { useWorkspace } from "../../state/workspace";
import type { SettingsData, SettingsPatch } from "../../types/api";
import { AppearanceSetting } from "./AppearanceSetting";
import { ConnectionSettings } from "./ConnectionSettings";
import { LocalServiceSettings } from "./LocalServiceSettings";

const panes = [
  ["storage", "数据与存储", "数据与存储目录"],
  ["connection", "跨机连接与密钥", "跨机连接与配对密钥"],
  ["profile", "个人资料", "个人资料"],
  ["appearance", "外观与通知", "外观与通知"],
  ["services", "本地服务状态", "本地服务运行状态"],
] as const;
type Pane = (typeof panes)[number][0];

export function SettingsPage({
  services,
  openConnection,
}: {
  services: DesktopServices;
  openConnection: boolean;
}) {
  const [pane, setPane] = useState<Pane>(
    openConnection ? "connection" : "storage",
  );
  const [destination, setDestination] = useState<Pane | null>(null);
  const settingsDirty = useWorkspace((state) => state.settingsDirty);
  const setSettingsDirty = useWorkspace((state) => state.setSettingsDirty);
  const ready = services.state.hub.status === "ready";
  const settings = useQuery({ ...queries.settings(), enabled: ready });
  useEffect(() => () => setSettingsDirty(false), [setSettingsDirty]);
  return (
    <div className="settings-split">
      <nav className="settings-nav" aria-label="设置分类">
        {panes.map(([value, label]) => (
          <button
            type="button"
            className={`settings-nav-btn${value === pane ? " active" : ""}`}
            aria-current={value === pane ? "page" : undefined}
            key={value}
            onClick={() => {
              if (value !== pane) {
                if (settingsDirty) setDestination(value);
                else setPane(value);
              }
            }}
          >
            {label}
          </button>
        ))}
      </nav>
      <div className="settings-content">
        <div className="settings-inner">
          <h2>{panes.find(([value]) => value === pane)?.[2]}</h2>
          {pane === "storage" && (
            <section className="surface-card" aria-label="数据库文件位置">
              <strong>数据库文件位置</strong>
              <dl>
                {(["hub", "studio"] as const).map((service) => (
                  <div key={service}>
                    <dt>{service === "hub" ? "Hub" : "Studio"}</dt>
                    <dd className="mono">
                      {services.state[service].databasePath ||
                        "服务未提供数据库路径"}
                    </dd>
                  </div>
                ))}
              </dl>
            </section>
          )}
          {pane === "services" ? (
            <LocalServiceSettings services={services} />
          ) : pane === "appearance" ? (
            <div className="surface-card">
              <AppearanceSetting />
              {ready && settings.data && (
                <NotificationSettings settings={settings.data} />
              )}
            </div>
          ) : !ready ? (
            <p role="status">Hub 服务尚未就绪</p>
          ) : pane === "connection" ? (
            <ConnectionSettings onDirtyChange={setSettingsDirty} />
          ) : settings.data ? (
            <SettingsForm
              key={pane}
              settings={settings.data}
              pane={pane}
              setDirty={setSettingsDirty}
            />
          ) : settings.isPending ? (
            <Loading />
          ) : null}
          {settings.isError && !["connection", "services"].includes(pane) && (
            <QueryError
              error={settings.error}
              retry={() => void settings.refetch()}
            />
          )}
        </div>
      </div>
      <Confirm
        open={destination !== null}
        title="放弃未保存的更改？"
        confirmLabel="放弃更改"
        onClose={() => setDestination(null)}
        onConfirm={() => {
          if (destination) setPane(destination);
          setSettingsDirty(false);
          setDestination(null);
        }}
      />
    </div>
  );
}

function useSaveSettings() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({
      patch,
      revision,
    }: {
      patch: SettingsPatch;
      revision: number;
    }) => desktopApi.updateSettings(patch, revision),
    onSuccess: (result) => {
      client.setQueryData(queries.settings().queryKey, result.settings);
      void client.invalidateQueries({ queryKey: ["node"] });
      toast.success("设置已保存");
    },
  });
}

function SettingsForm({
  settings,
  pane,
  setDirty,
}: {
  settings: SettingsData;
  pane: "storage" | "profile";
  setDirty: (dirty: boolean) => void;
}) {
  const [edit, setEdit] = useState<SettingsData | null>(null);
  const [discard, setDiscard] = useState(false);
  const client = useQueryClient();
  const current = edit ?? settings;
  const save = useSaveSettings();
  const reload = useMutation({
    mutationFn: desktopApi.getSettings,
    onSuccess: (value) => {
      client.setQueryData(queries.settings().queryKey, value);
      setEdit(null);
      setDiscard(false);
      save.reset();
    },
  });
  useEffect(() => {
    setDirty(edit !== null);
    return () => setDirty(false);
  }, [edit, setDirty]);
  return (
    <form
      className={`surface-card ${pane}-settings`}
      onSubmit={(event) => {
        event.preventDefault();
        if (save.isPending) return;
        const patch =
          pane === "profile"
            ? { profile: { display_name: current.profile.display_name.trim() } }
            : { storage: current.storage };
        save.mutate(
          { patch, revision: current.revision },
          { onSuccess: () => setEdit(null) },
        );
      }}
    >
      {pane === "storage" ? (
        (
          [
            ["data_directory", "Hub 数据目录偏好（仅记录）", "数据目录"],
            ["file_directory", "MCP 结果缓存的上级目录", "文件目录"],
          ] as const
        ).map(([field, label, pickerTitle]) => (
          <StoragePath
            key={field}
            label={label}
            pickerTitle={pickerTitle}
            value={current.storage[field]}
            disabled={save.isPending}
            onChange={(path) =>
              setEdit({
                ...current,
                storage: { ...current.storage, [field]: path },
              })
            }
          />
        ))
      ) : (
        <>
          <label className="setting-label" htmlFor="setDisplayName">
            显示名称
          </label>
          <input
            id="setDisplayName"
            className="input"
            value={current.profile.display_name}
            required
            maxLength={80}
            disabled={save.isPending}
            onChange={(e) =>
              setEdit({
                ...current,
                profile: { ...current.profile, display_name: e.target.value },
              })
            }
          />
          {current.profile.person_id && (
            <div className="member-id mono">
              成员 ID：{current.profile.person_id}
            </div>
          )}
        </>
      )}
      <div className="setting-submit">
        <button
          type="submit"
          className="btn-primary"
          disabled={
            save.isPending ||
            (pane === "profile" && !current.profile.display_name.trim())
          }
        >
          {pane === "storage" ? "保存目录配置" : "保存资料"}
        </button>
      </div>
      {save.isError && (
        <>
          <QueryError error={save.error} />
          <button
            type="button"
            className="chip-btn"
            onClick={() => setDiscard(true)}
          >
            载入最新设置
          </button>
        </>
      )}
      <Confirm
        open={discard}
        title="放弃未保存的更改？"
        confirmLabel="放弃更改"
        busy={reload.isPending}
        error={reload.error}
        onClose={() => setDiscard(false)}
        onConfirm={() => reload.mutate()}
      />
    </form>
  );
}
function StoragePath({
  label,
  pickerTitle,
  value,
  disabled,
  onChange,
}: {
  label: string;
  pickerTitle: string;
  value: string;
  disabled: boolean;
  onChange: (path: string) => void;
}) {
  const select = getDesktopBridge()?.selectDirectory;
  const picker = useMutation({
    mutationFn: async () =>
      select?.({
        title: `选择${pickerTitle}`,
        defaultPath: value || undefined,
        allowCreate: true,
      }),
    onSuccess: (path) => {
      if (path) onChange(path);
    },
  });
  const id = pickerTitle === "数据目录" ? "setDataDir" : "setFileDir";
  return (
    <>
      <label className="setting-label" htmlFor={id}>
        {label}
      </label>
      {select ? (
        <button
          type="button"
          id={id}
          className="input mono storage-path"
          aria-label={`选择${pickerTitle}`}
          disabled={disabled || picker.isPending}
          onClick={() => picker.mutate()}
        >
          {value}
        </button>
      ) : (
        <input
          id={id}
          className="input mono"
          required
          value={value}
          disabled={disabled}
          onChange={(event) => onChange(event.target.value)}
        />
      )}
      {picker.isError && <QueryError error={picker.error} />}
    </>
  );
}

function NotificationSettings({ settings }: { settings: SettingsData }) {
  const save = useSaveSettings();
  const refresh = useQueryClient();
  return (
    <>
      <p>任务通知偏好仅保存在本机，当前版本尚不推送系统通知。</p>
      {(
        [
          ["task_received", "收到跨机任务时通知"],
          ["task_completed", "跨机任务完成时通知"],
        ] as const
      ).map(([field, label]) => (
        <label className="settings-row" key={field}>
          <span>{label}</span>
          <input
            type="checkbox"
            checked={settings.notifications[field]}
            disabled={save.isPending}
            onChange={(event) =>
              save.mutate({
                patch: { notifications: { [field]: event.target.checked } },
                revision: settings.revision,
              })
            }
          />
        </label>
      ))}
      {save.isError && (
        <QueryError
          error={save.error}
          retry={() =>
            void refresh.invalidateQueries({
              queryKey: queries.settings().queryKey,
            })
          }
        />
      )}
    </>
  );
}
