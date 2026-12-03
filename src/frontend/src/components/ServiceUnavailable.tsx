import { useState } from "react";
import { CircleAlert } from "lucide-react";
import type { ServiceState } from "../lib/desktopBridge";
import { Button } from "./Button";
import { Loading } from "./Feedback";

export function ServiceUnavailable({
  service,
  restart,
  serviceName = "跨机",
}: {
  service: ServiceState;
  restart: () => Promise<unknown>;
  serviceName?: string;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  if (service.status === "starting" || service.status === "stopping") {
    return (
      <Loading
        label={
          service.status === "starting"
            ? `${serviceName}服务正在启动`
            : `${serviceName}服务正在停止`
        }
      />
    );
  }
  const retry = async () => {
    setBusy(true);
    setError("");
    try {
      await restart();
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "服务重启失败");
    } finally {
      setBusy(false);
    }
  };
  return (
    <section className="service-unavailable surface" role="alert">
      <h2>
        <CircleAlert size={22} /> {serviceName}服务暂不可用
      </h2>
      {service.diagnostics && <pre>{service.diagnostics}</pre>}
      {error && <p>{error}</p>}
      <Button onClick={() => void retry()} busy={busy}>
        重试启动
      </Button>
    </section>
  );
}
