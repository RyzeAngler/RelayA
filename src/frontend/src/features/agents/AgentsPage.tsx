import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { desktopApi } from "../../api/desktopApi";
import { formatErrorMessage } from "../../api/queries";
import { studioApi } from "../../api/studioApi";
import { studioQueries } from "../../api/studioQueries";
import { Loading, QueryError } from "../../components/ui";
import { AgentConfigGrid, isInstalledAgent } from "./AgentConfigGrid";
import "./catalog.css";

export function AgentsPage({ hubReady }: { hubReady: boolean }) {
  const catalog = useQuery(studioQueries.catalog());
  const client = useQueryClient();
  const studioScan = useMutation({
    mutationFn: studioApi.refreshCatalog,
    onSuccess: async (snapshot) => {
      await client.cancelQueries({
        queryKey: studioQueries.catalog().queryKey,
      });
      client.setQueryData(studioQueries.catalog().queryKey, snapshot);
      void client.invalidateQueries({ queryKey: ["studio", "models"] });
      void client.invalidateQueries({ queryKey: ["studio", "usage"] });
    },
  });

  const hubScan = useMutation({
    mutationFn: () => desktopApi.detectAgents(),
    onSettled: () =>
      Promise.all([
        client.invalidateQueries({ queryKey: ["agents"] }),
        client.invalidateQueries({ queryKey: ["task"] }),
        client.invalidateQueries({ queryKey: ["tasks"] }),
      ]),
  });
  const busy = studioScan.isPending || (hubReady && hubScan.isPending);
  function scan() {
    studioScan.mutate();
    if (hubReady) hubScan.mutate();
  }
  const installedCount = catalog.data?.agents.filter(isInstalledAgent).length;
  return (
    <div className="page-scroll studio-agents-page">
      <div className="page-full">
        <div className="catalog-heading">
          <div>
            <h1>本机智能体 CLI</h1>
            {installedCount !== undefined && (
              <span>已检测 {installedCount} 个运行时</span>
            )}
          </div>
          <button
            type="button"
            className="btn-secondary"
            aria-label="重新扫描本机"
            disabled={busy || catalog.isPending}
            onClick={scan}
          >
            ↻ 重新扫描本机
          </button>
        </div>
        {busy && <p role="status">正在扫描智能体…</p>}
        {studioScan.isError && (
          <QueryError
            error={
              new Error(
                "本机工作台扫描失败 · " + formatErrorMessage(studioScan.error),
              )
            }
            retry={() => studioScan.mutate()}
          />
        )}
        {hubReady && hubScan.isError && (
          <QueryError
            error={
              new Error(
                "跨机执行者扫描失败 · " + formatErrorMessage(hubScan.error),
              )
            }
            retry={() => hubScan.mutate()}
          />
        )}
        {hubReady &&
          hubScan.isSuccess &&
          hubScan.data.results.some((item) => item.error) && (
            <p role="status" className="muted">
              {hubScan.data.results
                .filter((item) => item.error)
                .map((item) => `跨机执行者 ${item.agent_type} · ${item.error}`)
                .join("；")}
            </p>
          )}
        {catalog.isError ? (
          <QueryError
            error={catalog.error}
            retry={() => void catalog.refetch()}
          />
        ) : catalog.isPending ? (
          <Loading />
        ) : (
          <AgentConfigGrid agents={catalog.data.agents} />
        )}
      </div>
    </div>
  );
}
