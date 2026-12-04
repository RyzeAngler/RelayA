import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { RefreshCw } from "lucide-react";
import { studioApi } from "../../api/studioApi";
import { studioQueries, useStudioMutation } from "../../api/studioQueries";
import { Button, Confirm, Loading, QueryError } from "../../components/ui";
import { formatDurationSeconds } from "../../lib/format";
import type { DiscoveredProcess } from "../../types/studio";

export function localizeProtectionReason(reason?: string): string {
  if (!reason) return "";
  if (reason.includes("current process or ancestor"))
    return "当前进程或父进程受保护，禁止直接关闭";
  if (reason.includes("interactive terminal"))
    return "交互式终端进程受保护，请在原终端关闭";
  if (reason.includes("active parent"))
    return "存在活跃父进程，仅允许关闭脱离终端的独立后台进程";
  if (reason.includes("isolated process group"))
    return "未处于独立进程组，避免误伤其他进程";
  if (reason.includes("Job ownership"))
    return "Windows 外部进程缺少已验证的 Job 归属，仅支持只读查看";
  return reason;
}

export function ExternalProcessesPanel() {
  const discovered = useQuery(studioQueries.discovered());
  const [selected, setSelected] = useState<DiscoveredProcess | null>(null);
  const terminate = useStudioMutation(
    [["studio", "discovered"]],
    studioApi.terminateProcess,
    () => setSelected(null),
  );
  return (
    <section className="external-processes surface">
      <header className="studio-section-heading">
        <h2>外部后台进程</h2>
        <Button
          busy={discovered.isFetching}
          onClick={() => void discovered.refetch()}
        >
          {!discovered.isFetching && <RefreshCw size={14} />}
          扫描进程
        </Button>
      </header>
      {discovered.isError ? (
        <QueryError
          error={discovered.error}
          retry={() => void discovered.refetch()}
        />
      ) : discovered.isPending ? (
        <Loading />
      ) : !discovered.data.processes.length ? (
        <p className="muted">未发现相关后台进程</p>
      ) : (
        discovered.data.processes.map((process) => {
          const reason = localizeProtectionReason(process.protection_reason);
          const ports = process.ports ?? [];
          return (
            <article
              className="external-process-row"
              key={`${process.pid}-${process.identity}`}
            >
              <div>
                <strong>{process.name}</strong>
                <code>{process.script_path || process.executable}</code>
                {process.arguments_known &&
                  process.arguments &&
                  process.arguments.length > 0 && (
                    <code className="external-process-args">
                      {process.arguments.join(" ")}
                    </code>
                  )}
              </div>
              <div className="daemon-metrics">
                <span>PID {process.pid}</span>
                {process.runtime_seconds > 0 && (
                  <span>
                    已运行 {formatDurationSeconds(process.runtime_seconds)}
                  </span>
                )}
              </div>
              <span>
                {process.ports_known
                  ? ports.length
                    ? `端口 ${ports.join("、")}`
                    : "未监听端口"
                  : "监听端口未知"}
              </span>
              <Button
                variant="danger"
                disabled={!process.can_terminate}
                title={reason}
                onClick={() => {
                  terminate.reset();
                  setSelected(process);
                }}
              >
                关闭进程
              </Button>
              {!process.can_terminate && reason && (
                <small className="muted">{reason}</small>
              )}
            </article>
          );
        })
      )}
      <Confirm
        open={Boolean(selected)}
        title="关闭外部进程？"
        description={
          selected
            ? `将关闭 ${selected.name}（PID ${selected.pid}）及其子进程。请确认这不是正在使用的会话。`
            : ""
        }
        confirmLabel="确认关闭进程"
        danger
        busy={terminate.isPending}
        error={terminate.error}
        onClose={() => {
          terminate.reset();
          setSelected(null);
        }}
        onConfirm={() => {
          if (selected) terminate.mutate(selected);
        }}
      />
    </section>
  );
}
