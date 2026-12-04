import "../hub.css";
import { useDeferredValue, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Monitor, Search, UsersRound } from "lucide-react";
import { queries } from "../../api/queries";
import {
  Avatar,
  Badge,
  CopyButton,
  EmptyState,
  Loading,
  Modal,
  Pagination,
  QueryError,
} from "../../components/ui";
import { formatDate } from "../../lib/format";
import type { NetworkCenter } from "../../state/workspace";

export function TeamPage({
  onNetwork,
}: {
  onNetwork: (center: NetworkCenter) => void;
}) {
  const [search, setSearch] = useState("");
  const query = useDeferredValue(search);
  const [page, setPage] = useState(1);
  const [selected, setSelected] = useState<string | null>(null);
  const members = useQuery(queries.team(query, page));
  const detail = useQuery({
    ...queries.member(selected ?? ""),
    enabled: Boolean(selected),
  });
  return (
    <section className="page-scroll hub-team" aria-label="组织">
      <div className="page-full">
        {(search ||
          page > 1 ||
          (members.data?.pagination.total_pages ?? 0) > 1) && (
          <label className="search-field">
            <Search size={16} />
            <input
              aria-label="搜索成员"
              value={search}
              placeholder="搜索成员或设备"
              onChange={(event) => {
                setSearch(event.target.value);
                setPage(1);
              }}
            />
          </label>
        )}
        {members.isError && (
          <QueryError
            error={members.error}
            retry={() => void members.refetch()}
          />
        )}
        {members.isPending ? (
          <Loading />
        ) : members.data?.items.length ? (
          <div className="mon-agents">
            {members.data.items.map((member) => {
              const online = member.presence_status === "online";
              return (
                <button
                  type="button"
                  className="card-25d hub-member"
                  key={member.person_id}
                  aria-label={`查看 ${member.display_name} 的详情`}
                  onClick={() => setSelected(member.person_id)}
                >
                  <span
                    className="aura"
                    style={{
                      background: online ? "var(--ok)" : "var(--text-muted)",
                    }}
                  />
                  <span className="hub-between">
                    <b>{member.display_name || member.person_id}</b>
                    <span className={`badge ${online ? "ok" : ""}`}>
                      ● {online ? "在线" : "离线"}
                    </span>
                  </span>
                  {member.current_device && (
                    <span className="mono hub-device">
                      {member.current_device.name}
                    </span>
                  )}
                  {member.latency_ms != null && (
                    <span className="mono hub-meta">
                      延迟 {member.latency_ms} ms
                    </span>
                  )}
                </button>
              );
            })}
          </div>
        ) : (
          !members.isError && (
            <EmptyState
              title={search ? "没有匹配的成员" : "暂无组织成员"}
              icon={<UsersRound />}
            />
          )
        )}
        {members.data && (
          <Pagination
            page={page}
            totalPages={members.data.pagination.total_pages}
            onChange={setPage}
          />
        )}
      </div>
      <Modal
        open={Boolean(selected)}
        onClose={() => setSelected(null)}
        title="成员详情"
        className="member-dialog"
      >
        {detail.isPending ? (
          <Loading />
        ) : detail.data ? (
          <>
            <div className="member-profile">
              <Avatar
                name={detail.data.display_name}
                src={detail.data.avatar_url}
                size="large"
              />
              <div>
                <h2>{detail.data.display_name}</h2>
                <Badge
                  tone={
                    detail.data.presence_status === "online"
                      ? "green"
                      : "neutral"
                  }
                >
                  {detail.data.presence_status === "online" ? "在线" : "离线"}
                </Badge>
              </div>
            </div>
            <div className="identity-line">
              <code>{detail.data.person_id}</code>
              <CopyButton value={detail.data.person_id} />
            </div>
            <dl className="metadata">
              <div>
                <dt>接收状态</dt>
                <dd>
                  {detail.data.can_receive_tasks
                    ? "可接收任务"
                    : detail.data.cannot_receive_reason || "暂不可接收"}
                </dd>
              </div>
              <div>
                <dt>最后在线</dt>
                <dd>{formatDate(detail.data.last_seen_at)}</dd>
              </div>
              <div>
                <dt>时区</dt>
                <dd>{detail.data.timezone}</dd>
              </div>
            </dl>
            <button
              type="button"
              className="btn-secondary"
              onClick={() => {
                if (selected) onNetwork({ kind: "person", id: selected });
              }}
            >
              协作图谱 ↗
            </button>
            <h3 className="subheading">设备</h3>
            {detail.data.devices.map((device) => (
              <div className="device-row" key={device.device_id}>
                <Monitor size={22} />
                <div>
                  <strong>{device.name}</strong>
                  <small>
                    {device.os} · {device.arch} · {device.suxuan.app_version}
                  </small>
                </div>
                <Badge
                  tone={device.suxuan.status === "online" ? "green" : "neutral"}
                >
                  {device.suxuan.status === "online" ? "在线" : "离线"}
                </Badge>
              </div>
            ))}
          </>
        ) : (
          <QueryError
            error={detail.error}
            retry={() => void detail.refetch()}
          />
        )}
      </Modal>
    </section>
  );
}
