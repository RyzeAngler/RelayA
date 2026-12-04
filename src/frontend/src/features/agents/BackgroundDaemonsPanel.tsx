import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Plus, Trash2 } from "lucide-react";
import { studioApi } from "../../api/studioApi";
import { studioQueries, useStudioMutation } from "../../api/studioQueries";
import {
  Badge,
  Button,
  Confirm,
  EmptyState,
  IconButton,
  Loading,
  QueryError,
} from "../../components/ui";
import { formatRelativeTime } from "../../lib/format";
import type { BackgroundService } from "../../types/studio";
import { ExternalProcessesPanel } from "./ExternalProcessesPanel";
import { ServiceRegistrationDialog } from "./ServiceRegistrationDialog";

const stateNames = {
  stopped: "已停止",
  starting: "启动中",
  running: "运行中",
  stopping: "停止中",
  crashed: "已退出",
};

export function BackgroundDaemonsPanel() {
  const services = useQuery(studioQueries.services());
  const [adding, setAdding] = useState(false);
  return (
    <section className="daemon-section">
      <header className="studio-section-heading">
        <h2>本机后台常驻进程</h2>
        <Button onClick={() => setAdding(true)}>
          <Plus size={15} />
          添加后台服务
        </Button>
      </header>
      <div className="surface daemon-list">
        {services.isPending ? (
          <Loading />
        ) : services.isError ? (
          <QueryError
            error={services.error}
            retry={() => void services.refetch()}
          />
        ) : services.data.services.length ? (
          services.data.services.map((service) => (
            <DaemonRow key={service.id} service={service} />
          ))
        ) : (
          <EmptyState title="还没有后台服务" />
        )}
      </div>
      <ExternalProcessesPanel />
      {adding && <ServiceRegistrationDialog onClose={() => setAdding(false)} />}
    </section>
  );
}

function DaemonRow({ service }: { service: BackgroundService }) {
  const [action, setAction] = useState<"stop" | "restart" | "delete" | null>(
    null,
  );
  const mutate = useStudioMutation(
    [["studio", "services"]],
    (next: "start" | "stop" | "restart" | "delete") =>
      next === "delete"
        ? studioApi.deleteService(service.id)
        : studioApi.serviceAction(service.id, next),
    () => setAction(null),
  );
  const active = ["running", "starting", "stopping"].includes(service.status);
  const transitional = ["starting", "stopping"].includes(service.status);
  return (
    <article className="daemon-row">
      <div className="daemon-name">
        <h3>{service.name}</h3>
        <code>
          {service.command} {service.args.join(" ")}
        </code>
        {service.last_error && (
          <details>
            <summary>查看诊断</summary>
            <pre>{service.last_error}</pre>
          </details>
        )}
      </div>
      <Badge
        tone={
          service.status === "running"
            ? "green"
            : service.status === "crashed"
              ? "red"
              : "neutral"
        }
      >
        {stateNames[service.status]}
      </Badge>
      <div className="daemon-metrics">
        <span>{service.pid ? `PID ${service.pid}` : "—"}</span>
        {service.started_at && active && (
          <span>{formatRelativeTime(service.started_at)}启动</span>
        )}
        {service.port_hint > 0 && <span>端口 {service.port_hint}</span>}
      </div>
      <div className="daemon-actions">
        {active ? (
          <>
            <Button
              disabled={transitional || mutate.isPending}
              onClick={() => {
                mutate.reset();
                setAction("restart");
              }}
            >
              重启进程
            </Button>
            <Button
              variant="danger"
              disabled={transitional || mutate.isPending}
              onClick={() => {
                mutate.reset();
                setAction("stop");
              }}
            >
              关闭进程
            </Button>
          </>
        ) : (
          <Button
            variant="primary"
            busy={mutate.isPending}
            onClick={() => mutate.mutate("start")}
          >
            启动服务
          </Button>
        )}
        <IconButton
          label={`删除服务 ${service.name}`}
          disabled={active || mutate.isPending}
          onClick={() => {
            mutate.reset();
            setAction("delete");
          }}
        >
          <Trash2 size={15} />
        </IconButton>
      </div>
      {mutate.isError && action === null && (
        <div className="daemon-row-error">
          <QueryError
            error={mutate.error}
            retry={() => mutate.mutate("start")}
          />
        </div>
      )}
      <Confirm
        open={action !== null}
        title={
          action === "delete"
            ? "删除服务？"
            : action === "restart"
              ? "重启进程？"
              : "关闭进程？"
        }
        description={
          action === "delete"
            ? `将删除「${service.name}」的服务配置。`
            : `将关闭「${service.name}」及其全部子进程${action === "restart" ? "，然后重新启动。" : "。"}`
        }
        confirmLabel={
          action === "delete"
            ? "删除服务"
            : action === "restart"
              ? "重启进程"
              : "关闭进程"
        }
        danger={action !== "restart"}
        busy={mutate.isPending}
        error={mutate.error}
        onClose={() => {
          mutate.reset();
          setAction(null);
        }}
        onConfirm={() => {
          if (action) mutate.mutate(action);
        }}
      />
    </article>
  );
}
