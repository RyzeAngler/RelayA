import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { monitorQueries } from "../../api/monitorApi";
import { Loading, QueryError } from "../../components/ui";
import type { CapabilityKind } from "../../types/monitor";
import type { StudioAgentType } from "../../types/studio";

const filters: { key: CapabilityKind | "all"; label: string }[] = [
  { key: "all", label: "全部" },
  { key: "tool", label: "Tools" },
  { key: "mcp", label: "MCPs" },
  { key: "skill", label: "Skills" },
  { key: "rule", label: "规则" },
];

export function CapabilitiesTable({ agent }: { agent: StudioAgentType }) {
  const [kind, setKind] = useState<CapabilityKind | "all">("all");
  const items = useQuery(monitorQueries.capabilities(agent, kind));
  return (
    <div className="surface-card">
      <div className="mon-table-heading">
        <span>Tools / MCPs / Skills / 规则调用明细</span>
        <div className="seg-pills" aria-label="调用类型">
          {filters.map((filter) => (
            <button
              type="button"
              key={filter.key}
              className={`seg-pill${kind === filter.key ? " active" : ""}`}
              data-mct={filter.label}
              aria-pressed={kind === filter.key}
              onClick={() => setKind(filter.key)}
            >
              {filter.label}
            </button>
          ))}
        </div>
      </div>
      {items.isPending ? (
        <Loading />
      ) : items.isError ? (
        <QueryError error={items.error} retry={() => void items.refetch()} />
      ) : (
        <div className="mon-table-scroll">
          <table className="table capability-table">
            <thead>
              <tr>
                <th scope="col">类型</th>
                <th scope="col">名称</th>
                <th scope="col">所属模块 / Server</th>
                <th scope="col">调用次数</th>
                <th scope="col">累计耗时</th>
                <th scope="col">估算上下文开销</th>
              </tr>
            </thead>
            <tbody>
              {items.data.items.length ? (
                items.data.items.map((item) => (
                  <tr key={item.id}>
                    <td>
                      <span className="badge muted">
                        ●{" "}
                        {filters.find(
                          (filter) => filter.key === item.capability_kind,
                        )?.label ?? item.capability_kind}
                      </span>
                    </td>
                    <td className="mono">{item.name}</td>
                    <td className="mono mon-secondary">
                      {item.server_or_namespace || "—"}
                    </td>
                    <td className="mono">
                      {item.call_count.toLocaleString()} 次
                    </td>
                    <td className="mono">
                      {item.duration_ms > 0
                        ? `${(item.duration_ms / 1000).toFixed(2)} s`
                        : "未知"}
                    </td>
                    <td className="mon-secondary">
                      {item.estimated_tokens_known
                        ? `${item.estimated_tokens.toLocaleString()} tok`
                        : "未知"}
                    </td>
                  </tr>
                ))
              ) : (
                <tr>
                  <td colSpan={6} className="mon-empty">
                    暂无该分类调用记录
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}
