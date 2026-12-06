import type { AgentUsageSummary } from "../../types/monitor";

export function tokenCount(value: number): string {
  return new Intl.NumberFormat("zh-CN", {
    notation: value >= 10000 ? "compact" : "standard",
    maximumFractionDigits: 1,
  }).format(value);
}

export function UsageMetrics({ summary }: { summary: AgentUsageSummary }) {
  const metrics = [
    {
      label: "Token 消耗",
      value: `${tokenCount(summary.total_tokens)} tok`,
      detail: `${summary.requests} 次用量记录`,
    },
    {
      label: "平均首字响应 (TTFT)",
      value:
        summary.ttft_ms === null
          ? "—"
          : `${(summary.ttft_ms / 1000).toFixed(2)} s`,
    },
    {
      label: "平均生成速度 (TPS)",
      value:
        summary.tps === null ? "—" : `${Number(summary.tps.toFixed(1))} tok/s`,
    },
  ];
  return (
    <div className="mon-kpis-3">
      {metrics.map(({ label, value, detail }) => (
        <div key={label} className="surface-card monitor-kpi">
          <span className="mon-metric-label">{label}</span>
          <span className="mono mon-metric-value">{value}</span>
          {detail && <span className="mon-metric-detail">{detail}</span>}
        </div>
      ))}
    </div>
  );
}
