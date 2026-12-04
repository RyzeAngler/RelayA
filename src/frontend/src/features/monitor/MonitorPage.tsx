import { useState, type CSSProperties } from "react";
import { useQuery } from "@tanstack/react-query";
import { monitorApi, monitorQueries } from "../../api/monitorApi";
import { useStudioMutation } from "../../api/studioQueries";
import { Loading, QueryError } from "../../components/ui";
import type { StudioAgentType } from "../../types/studio";
import { UsageMetrics, tokenCount } from "./UsageMetrics";
import { AgentIcon, agentPalette } from "../studio/AgentIcon";
import "../agents/catalog.css";
import { CapabilitiesTable } from "./CapabilitiesTable";

export function MonitorPage() {
  const [selected, setAgent] = useState<StudioAgentType>();
  const overview = useQuery(monitorQueries.overview());
  const items = [...(overview.data?.agents ?? [])].sort((left, right) =>
    (left.display_name || left.agent_type).localeCompare(
      right.display_name || right.agent_type,
      "zh-CN",
      { numeric: true },
    ),
  );
  const agent =
    items.find((item) => item.agent_type === selected)?.agent_type ??
    items[0]?.agent_type;
  const refresh = useStudioMutation([["studio", "usage"]], monitorApi.refresh);
  return (
    <div className="page-scroll monitor-page">
      <div className="page-full">
        <div className="catalog-heading">
          <div>
            <h1>用量监控</h1>
            {overview.data && (
              <div className="mono">
                已记录消耗 {tokenCount(overview.data.total_tokens)} tok
              </div>
            )}
          </div>
          <button
            type="button"
            className="btn-secondary"
            onClick={() => refresh.mutate()}
            disabled={refresh.isPending}
            aria-label="立即刷新"
          >
            {refresh.isPending ? "刷新中…" : "↻ 立即刷新"}
          </button>
        </div>
        {refresh.isError && (
          <QueryError error={refresh.error} retry={() => refresh.mutate()} />
        )}
        {overview.isError && (
          <QueryError
            error={overview.error}
            retry={() => void overview.refetch()}
          />
        )}
        {items.length > 0 && (
          <div className="mon-agents" aria-label="选择监控智能体">
            {items.map((item) => {
              const type = item.agent_type;
              const { color, glow } = agentPalette(type);
              const active = agent === type;
              return (
                <button
                  type="button"
                  key={type}
                  className={`mon-agent-card monitor-agent-card${active ? " active" : ""}`}
                  style={
                    {
                      "--active-clr": color,
                      "--active-glow": glow,
                    } as CSSProperties
                  }
                  data-mon-sel={type}
                  aria-pressed={active}
                  title={item.installed === false ? "历史用量" : undefined}
                  onClick={() => setAgent(type)}
                >
                  <div
                    className="aura"
                    style={{ background: color, opacity: active ? 0.28 : 0.1 }}
                  />
                  <div className="mon-agent-name">
                    <AgentIcon type={type} size={20} />
                    <span>{item.display_name || type}</span>
                  </div>
                  <div className="mono mon-total">
                    {tokenCount(item.total_tokens)} tok
                  </div>
                </button>
              );
            })}
          </div>
        )}
        {overview.isPending && <Loading />}
        {overview.isSuccess && !agent && <p role="status">暂无用量记录</p>}
        {agent && <AgentUsageDetail agent={agent} />}
      </div>
    </div>
  );
}

function AgentUsageDetail({ agent }: { agent: StudioAgentType }) {
  const summary = useQuery(monitorQueries.summary(agent));
  if (summary.isPending) return <Loading />;
  if (summary.isError)
    return (
      <QueryError error={summary.error} retry={() => void summary.refetch()} />
    );
  return (
    <>
      <UsageMetrics summary={summary.data} />
      <CapabilitiesTable key={agent} agent={agent} />
    </>
  );
}
