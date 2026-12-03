import { useState } from "react";
import { AlertTriangle } from "lucide-react";
import { Button } from "../components/ui";
import type { ServiceState } from "../lib/desktopBridge";
export function ServiceBanner({
  service,
  name,
  restart,
}: {
  service: ServiceState;
  name: "Hub" | "Studio";
  restart: () => Promise<unknown>;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  return (
    <div className="service-banner" role="alert">
      <AlertTriangle size={17} />
      <div>
        <strong>
          {name === "Hub" ? "跨机服务暂不可用" : "本机工作台服务暂不可用"}
        </strong>
        {service.diagnostics && (
          <details>
            <summary>查看诊断</summary>
            <pre>{service.diagnostics}</pre>
          </details>
        )}
        {error && <p>{error}</p>}
      </div>
      <Button
        busy={busy}
        onClick={() => {
          setBusy(true);
          setError("");
          void restart()
            .catch((cause: unknown) =>
              setError(cause instanceof Error ? cause.message : "服务重启失败"),
            )
            .finally(() => setBusy(false));
        }}
      >
        重试启动 {name}
      </Button>
    </div>
  );
}
