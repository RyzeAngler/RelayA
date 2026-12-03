import type { AgentUsageSummary } from "../../types/monitor";
export function tokenCount(value: number): string {
  return new Intl.NumberFormat("zh-CN", {
    notation: value >= 10000 ? "compact" : "standard",
    maximumFractionDigits: 1,
  }).format(value);
}
export function UsageMetrics({ summary }: { summary: AgentUsageSummary }) {
  const values = [
    {
      label: "Token 消耗",
      value: `${tokenCount(summary.total_tokens)} tok`,
      detail: `${summary.requests} 次用量记录`,
    },
    {
      label: "缓存命中率",
      value:
        summary.cache_hit_rate === null
          ? "—"
          : `${(summary.cache_hit_rate * 100).toFixed(1)}%`,
      detail: `非缓存 ${tokenCount(summary.uncached_input_tokens)} / 缓存读取 ${tokenCount(summary.cached_input_tokens)}${summary.cache_write_tokens > 0 ? ` / 缓存写入 ${tokenCount(summary.cache_write_tokens)}` : ""}`,
    },
    {
      label: "平均首字响应 (TTFT)",
      value:
        summary.ttft_ms === null ? "—" : `${Math.round(summary.ttft_ms)} ms`,
      detail: summary.ttft_ms === null ? "暂无首字响应数据" : "已观测请求",
    },
    {
      label: "平均生成速度 (TPS)",
      value: summary.tps === null ? "—" : `${summary.tps.toFixed(1)} tok/s`,
      detail:
        summary.estimated_cost_usd === null
          ? "暂无费用估算"
          : `估算费用 $${summary.estimated_cost_usd.toFixed(4)}`,
    },
  ];
  return (
    <div className="monitor-kpi-grid">
      {values.map((value) => (
        <article className="surface monitor-kpi" key={value.label}>
          <h2>{value.label}</h2>
          <strong>{value.value}</strong>
          <p className="muted">{value.detail}</p>
        </article>
      ))}
    </div>
  );
}
