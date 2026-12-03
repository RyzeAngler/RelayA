import { useMutation } from "@tanstack/react-query";
import type { DesktopServices } from "../../api/useDesktopServices";
import { Button, QueryError } from "../../components/ui";
import type { ServiceName, ServiceState } from "../../lib/desktopBridge";
import type { SettingsData } from "../../types/api";

export function LocalServiceSettings({
  settings,
  services,
}: {
  settings: SettingsData;
  services: DesktopServices;
}) {
  return (
    <>
      <section
        className="surface local-services-settings"
        aria-label="本机服务"
      >
        <h2>本机服务</h2>
        {(["studio", "hub"] as const).map((name) => (
          <ServiceRow
            key={name}
            name={name}
            state={services.state[name]}
            managed={services.managed}
            restart={services.restart}
          />
        ))}
      </section>
      <details className="technical-details node-info">
        <summary>本机节点</summary>
        <dl className="metadata">
          <div>
            <dt>名称</dt>
            <dd>{settings.suxuan.name}</dd>
          </div>
          <div>
            <dt>版本</dt>
            <dd>{settings.suxuan.app_version || "—"}</dd>
          </div>
          <div>
            <dt>监听地址</dt>
            <dd>{settings.suxuan.listen_address || "—"}</dd>
          </div>
          <div>
            <dt>时区</dt>
            <dd>{settings.timezone}</dd>
          </div>
        </dl>
      </details>
    </>
  );
}
const stateLabel: Record<ServiceState["status"], string> = {
  ready: "在线",
  failed: "异常",
  stopped: "已停止",
  starting: "正在启动",
  stopping: "正在停止",
};
function ServiceRow({
  name,
  state,
  managed,
  restart,
}: {
  name: ServiceName;
  state: ServiceState;
  managed: boolean;
  restart: (name: ServiceName) => Promise<unknown>;
}) {
  const action = useMutation({ mutationFn: () => restart(name) });
  return (
    <div className="local-service-row">
      <strong>{name === "studio" ? "Studio" : "Hub"}</strong>
      <span>{stateLabel[state.status]}</span>
      {managed && (
        <Button
          type="button"
          busy={action.isPending}
          disabled={state.status === "starting" || state.status === "stopping"}
          onClick={() => action.mutate()}
        >
          重启服务
        </Button>
      )}
      {action.isError && (
        <QueryError error={action.error} retry={() => action.mutate()} />
      )}
    </div>
  );
}
