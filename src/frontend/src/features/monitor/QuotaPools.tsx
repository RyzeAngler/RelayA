import { useEffect, useState } from "react";
import { Badge } from "../../components/ui";
import type { AgentUsageSummary } from "../../types/monitor";
const breakdownLabels: Record<string, string> = {
  system_prompt: "系统提示",
  user_rules: "用户规则",
  mcp_tools: "MCP 工具",
  builtin_tools: "内置 Tools",
  skills: "Skills 技能",
  user_messages: "用户消息",
  assistant_messages: "模型回复",
  tool_results: "工具返回",
  subagent_messages: "子智能体消息",
  checkpoints: "检查点 / 交接",
};
function resetCountdown(value: string, now: number): string {
  const remaining = Math.max(0, new Date(value).getTime() - now);
  if (!Number.isFinite(remaining)) return "重置时间未知";
  if (remaining === 0) return "等待配额更新";
  const minutes = Math.ceil(remaining / 60000);
  return `${Math.floor(minutes / 60)} 小时 ${minutes % 60} 分钟后重置`;
}
export function QuotaPools({ summary }: { summary: AgentUsageSummary }) {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 30000);
    return () => clearInterval(timer);
  }, []);
  return (
    <div className="monitor-detail-grid">
      <section className="surface monitor-panel">
        <header>
          <h2>配额与上下文状态</h2>
        </header>
        {summary.quota_pools.length ? (
          summary.quota_pools.map((pool, index) => (
            <article
              className="quota-pool inset"
              key={pool.id || `${pool.provider}-${pool.pool_name}-${index}`}
            >
              <div>
                <strong>{pool.pool_name}</strong>
                <Badge tone={pool.stale ? "amber" : "neutral"}>
                  {pool.stale ? "快照已过期" : "最新快照"}
                </Badge>
              </div>
              <strong>
                {pool.remaining_percent === null
                  ? "配额余量未知"
                  : `剩余 ${pool.remaining_percent.toFixed(1)}%`}
              </strong>
              {pool.remaining_percent !== null && (
                <progress
                  max={100}
                  value={pool.remaining_percent}
                  aria-label={`${pool.pool_name} 剩余配额`}
                />
              )}
              <p className="muted">
                {pool.reset_at
                  ? resetCountdown(pool.reset_at, now)
                  : "重置时间未知"}
              </p>
              <small>{pool.source_note}</small>
            </article>
          ))
        ) : (
          <p className="monitor-unknown">订阅配额未知</p>
        )}
        <div className="monitor-source">
          <strong>
            {summary.context.status === "exact" &&
            summary.context.percent !== null
              ? `上下文占用 ${summary.context.percent.toFixed(1)}%`
              : "上下文占用未知"}
          </strong>
          <p className="muted">
            {summary.diagnostic ||
              sourceLabel(summary.data_source, summary.usage_granularity)}
          </p>
        </div>
      </section>
      <section className="surface monitor-panel">
        <header>
          <h2>最近请求上下文构成</h2>
          <Badge>10 类明细</Badge>
        </header>
        {summary.breakdown.length ? (
          <div className="context-breakdown">
            {summary.breakdown.map((item) => (
              <div key={item.category}>
                <span>{breakdownLabels[item.category] ?? item.category}</span>
                <strong>
                  {item.tokens === null
                    ? "未知"
                    : `${item.tokens.toLocaleString()} tok`}
                </strong>
              </div>
            ))}
          </div>
        ) : (
          <p className="monitor-unknown">暂无精确构成数据</p>
        )}
      </section>
    </div>
  );
}
function sourceLabel(source: string, granularity: string): string {
  const sources: Record<string, string> = {
    cli_stream: "本地会话流",
    local_quota_poll: "本地只读配额",
    optional_observer: "本地观测",
  };
  const kinds: Record<string, string> = {
    single_request: "单次请求",
    turn_aggregate: "单轮累计",
    session_delta: "会话增量",
  };
  return `${sources[source] ?? (source || "数据源未知")} · ${kinds[granularity] ?? (granularity || "粒度未知")}`;
}
