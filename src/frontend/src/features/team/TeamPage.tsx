import { useDeferredValue, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  ChevronRight,
  Monitor,
  Network,
  Search,
  UsersRound,
} from "lucide-react";
import { queries } from "../../api/queries";
import {
  Avatar,
  Badge,
  CopyButton,
  EmptyState,
  IconButton,
  Loading,
  Modal,
  Pagination,
  QueryError,
} from "../../components/ui";
import { formatDate, formatShortId } from "../../lib/format";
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
    <div className="page">
      <header className="page-heading">
        <div className="heading-group">
          <h1>组织</h1>
          {members.data && (
            <span className="heading-count">
              {members.data.pagination.total} 位成员
            </span>
          )}
        </div>
        <label className="search-field">
          <Search size={18} />
          <input
            aria-label="搜索成员"
            placeholder="搜索成员或设备"
            value={search}
            onChange={(event) => {
              setSearch(event.target.value);
              setPage(1);
            }}
          />
        </label>
      </header>
      {members.isError && (
        <QueryError
          error={members.error}
          retry={() => void members.refetch()}
        />
      )}
      {members.isPending ? (
        <Loading />
      ) : members.data?.items.length ? (
        <div className="member-grid">
          {members.data.items.map((member) => (
            <article className="surface member-card" key={member.person_id}>
              <div className="member-top">
                <Avatar
                  name={member.display_name}
                  src={member.avatar_url}
                  size="large"
                />
                <Badge
                  tone={
                    member.presence_status === "online" ? "green" : "neutral"
                  }
                >
                  {member.presence_status === "online" ? "在线" : "离线"}
                </Badge>
              </div>
              <h2>{member.display_name || "未命名成员"}</h2>
              <p className="muted member-id">
                {formatShortId(member.person_id)}
              </p>
              <div className="member-device">
                <Monitor size={17} />
                <span>{member.current_device?.name || "暂无在线设备"}</span>
                {member.latency_ms !== null && (
                  <small>{member.latency_ms} ms</small>
                )}
              </div>
              <div className="member-card-footer">
                <span
                  className={
                    member.can_receive_tasks ? "success-text" : "muted"
                  }
                >
                  {member.can_receive_tasks ? "可接收任务" : "暂不可接收"}
                </span>
                <div className="button-row">
                  <IconButton
                    label={`查看 ${member.display_name} 的协作关系`}
                    onClick={() =>
                      onNetwork({ kind: "person", id: member.person_id })
                    }
                  >
                    <Network />
                  </IconButton>
                  <IconButton
                    label={`查看 ${member.display_name} 的详情`}
                    onClick={() => setSelected(member.person_id)}
                  >
                    <ChevronRight />
                  </IconButton>
                </div>
              </div>
            </article>
          ))}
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
            <h3 className="subheading">设备</h3>
            {detail.data.devices.map((device) => (
              <div className="device-row" key={device.device_id}>
                <Monitor size={22} />
                <div>
                  <strong>{device.name}</strong>
                  <small>
                    {device.os} · {device.arch} · {device.relaya.app_version}
                  </small>
                </div>
                <Badge
                  tone={device.relaya.status === "online" ? "green" : "neutral"}
                >
                  {device.relaya.status === "online" ? "在线" : "离线"}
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
    </div>
  );
}
