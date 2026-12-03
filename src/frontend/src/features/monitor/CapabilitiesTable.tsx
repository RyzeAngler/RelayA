import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { monitorQueries } from "../../api/monitorApi";
import { Badge, EmptyState, Loading, QueryError } from "../../components/ui";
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
    <section className="surface capability-panel">
      <header className="studio-section-heading">
        <h2>Tools / MCPs / Skills / 规则调用明细</h2>
        <div className="studio-segmented" aria-label="调用类型">
          {filters.map((filter) => (
            <button
              type="button"
              key={filter.key}
              className={kind === filter.key ? "active" : ""}
              aria-pressed={kind === filter.key}
              onClick={() => setKind(filter.key)}
            >
              {filter.label}
            </button>
          ))}
        </div>
      </header>
      {items.isPending ? (
        <Loading />
      ) : items.isError ? (
        <QueryError error={items.error} retry={() => void items.refetch()} />
      ) : items.data.items.length ? (
        <div className="capability-table-scroll">
          <table className="capability-table">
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
              {items.data.items.map((item) => (
                <tr key={item.id}>
                  <td>
                    <Badge
                      tone={
                        item.capability_kind === "mcp" ? "violet" : "neutral"
                      }
                    >
                      {filters.find(
                        (filter) => filter.key === item.capability_kind,
                      )?.label ?? item.capability_kind}
                    </Badge>
                  </td>
                  <th scope="row">
                    <code>{item.name}</code>
                  </th>
                  <td>{item.server_or_namespace || "—"}</td>
                  <td>{item.call_count.toLocaleString()} 次</td>
                  <td>
                    {item.duration_ms > 0
                      ? `${(item.duration_ms / 1000).toFixed(2)} s`
                      : "未知"}
                  </td>
                  <td>
                    {item.estimated_tokens_known
                      ? `${item.estimated_tokens.toLocaleString()} tok`
                      : "未知"}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : (
        <EmptyState title="暂无此类调用记录" />
      )}
    </section>
  );
}
