import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { RefreshCw } from "lucide-react";
import { monitorApi, monitorQueries } from "../../api/monitorApi";
import { studioQueries, useStudioMutation } from "../../api/studioQueries";
import { Badge, Button, Loading, QueryError } from "../../components/ui";
import {
  BUILTIN_AGENT_LABELS,
  formatAgentFallback,
  type StudioAgentType,
} from "../../types/studio";
import { UsageMetrics, tokenCount } from "./UsageMetrics";
import { QuotaPools } from "./QuotaPools";
import { CapabilitiesTable } from "./CapabilitiesTable";

export function MonitorPage() {
  const [selected, setAgent] = useState<StudioAgentType>();
  const overview = useQuery(monitorQueries.overview());
  const catalog = useQuery(studioQueries.catalog());
  const items = overview.data?.agents ?? [];
  const agent =
    items.find((item) => item.agent_type === selected)?.agent_type ??
    items[0]?.agent_type;
  const refresh = useStudioMutation(monitorApi.refresh);

  const catalogNames = new Map(
    (catalog.data?.agents ?? []).map((entry) => [
      entry.agent_type,
      entry.display_name,
    ]),
  );
  const labelFor = (item: (typeof items)[number]) =>
    item.display_name ||
    catalogNames.get(item.agent_type) ||
    BUILTIN_AGENT_LABELS[item.agent_type] ||
    formatAgentFallback(item.agent_type);

  return (
    <div className="page monitor-page">
      <header className="page-heading">
        <div>
          <h1>用量监控</h1>
          {overview.data && (
            <p className="muted">
              已记录消耗 {tokenCount(overview.data.total_tokens)} tok
            </p>
          )}
        </div>
        <Button onClick={() => refresh.mutate()} busy={refresh.isPending}>
          {!refresh.isPending && <RefreshCw size={15} />}
          立即刷新
        </Button>
      </header>
      {refresh.isError && (
        <QueryError error={refresh.error} retry={() => refresh.mutate()} />
      )}
      {overview.isError && (
        <QueryError
          error={overview.error}
          retry={() => void overview.refetch()}
        />
      )}
      <div className="monitor-agent-bar" aria-label="选择监控智能体">
        {items.map((item) => {
          const type = item.agent_type;
          return (
            <button
              type="button"
              key={type}
              className={`surface monitor-agent-card ${agent === type ? "selected" : ""}`}
              aria-pressed={agent === type}
              onClick={() => setAgent(type)}
            >
              <div>
                <strong>{labelFor(item)}</strong>
                {item.installed === false && (
                  <span className="monitor-history-tag">历史用量</span>
                )}
                <Badge tone={agent === type ? "violet" : "neutral"}>
                  {item?.context.status === "exact" &&
                  item.context.percent !== null
                    ? `上下文 ${item.context.percent.toFixed(1)}%`
                    : "上下文占用未知"}
                </Badge>
              </div>
              <b>{item ? `${tokenCount(item.total_tokens)} tok` : "—"}</b>
            </button>
          );
        })}
      </div>
      {overview.isPending && <Loading />}
      {overview.isSuccess && !agent && (
        <p role="status">暂无可监控的本机 Agent 或历史用量</p>
      )}
      {agent && <AgentUsageDetail agent={agent} />}
    </div>
  );
}

function AgentUsageDetail({ agent }: { agent: StudioAgentType }) {
  const summary = useQuery(monitorQueries.summary(agent));
  return (
    <>
      {summary.isPending ? (
        <Loading />
      ) : summary.isError ? (
        <QueryError
          error={summary.error}
          retry={() => void summary.refetch()}
        />
      ) : (
        <>
          <UsageMetrics summary={summary.data} />
          <QuotaPools summary={summary.data} />
          <CapabilitiesTable key={agent} agent={agent} />
        </>
      )}
    </>
  );
}
