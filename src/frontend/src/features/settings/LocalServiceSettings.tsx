import { useMutation, useQuery } from "@tanstack/react-query";
import { queries } from "../../api/queries";
import { studioQueries } from "../../api/studioQueries";
import type { DesktopServices } from "../../api/useDesktopServices";
import { QueryError } from "../../components/ui";
import type { ServiceState } from "../../lib/desktopBridge";

const stateLabel: Record<ServiceState["status"], string> = {
  ready: "运行中",
  failed: "启动失败",
  stopped: "已停止",
  starting: "启动中",
  stopping: "停止中",
};
export function LocalServiceSettings({
  services,
}: {
  services: DesktopServices;
}) {
  const studio = useQuery({
    ...studioQueries.health(),
    enabled: !services.managed,
  });
  const hub = useQuery({ ...queries.node(), enabled: !services.managed });
  const restart = useMutation({ mutationFn: services.restart });
  return (
    <div className="surface-card">
      {(["studio", "hub"] as const).map((name) => {
        const service = services.state[name];
        const probe = name === "studio" ? studio : hub;
        const status = services.managed
          ? service.status
          : probe.isPending
            ? "starting"
            : probe.isError
              ? "failed"
              : "ready";
        return (
          <div key={name} className="settings-row">
            <div>
              <strong className="mono">suxuan-{name}</strong>
              {service.baseUrl && (
                <div className="service-address mono">
                  {service.baseUrl.replace(/^https?:\/\//, "")}
                </div>
              )}
            </div>
            <div className="theme-choices">
              <span className={`badge ${status === "ready" ? "ok" : "warn"}`}>
                ● {stateLabel[status]}
              </span>
              {["failed", "stopped"].includes(status) && (
                <button
                  type="button"
                  className="chip-btn"
                  disabled={restart.isPending}
                  onClick={() =>
                    services.managed
                      ? restart.mutate(name)
                      : void probe.refetch()
                  }
                >
                  重试
                </button>
              )}
            </div>
          </div>
        );
      })}
      {restart.isError && <QueryError error={restart.error} />}
    </div>
  );
}
