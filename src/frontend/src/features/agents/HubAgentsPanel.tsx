import { useState, type ReactNode } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowUpRight, Bot, Check, RefreshCw, Sparkles } from "lucide-react";
import { toast } from "sonner";
import { desktopApi } from "../../api/desktopApi";
import { queries } from "../../api/queries";
import {
  Badge,
  Button,
  EmptyState,
  Loading,
  QueryError,
} from "../../components/ui";
import { formatDate, formatRelativeTime } from "../../lib/format";
import { useWorkspace } from "../../state/workspace";
import type { AgentDetectionData, AgentType } from "../../types/api";

const AGENT_META: Record<AgentType, { displayName: string; icon: ReactNode }> =
  {
    codex: { displayName: "Codex", icon: <Bot size={32} strokeWidth={1.6} /> },
    claude: {
      displayName: "Claude Code",
      icon: <Sparkles size={32} strokeWidth={1.6} />,
    },
  };

export function HubAgentsPanel() {
  const agents = useQuery(queries.agents());
  const settings = useQuery(queries.settings());
  const client = useQueryClient();
  const openTask = useWorkspace((state) => state.openTask);
  const [detection, setDetection] = useState<AgentDetectionData | null>(null);
  const detect = useMutation({
    mutationFn: () => desktopApi.detectAgents(),
    onSuccess: (result) => {
      setDetection(result);
      void client.invalidateQueries({ queryKey: ["agents"] });
      toast[result.status === "failed" ? "error" : "success"](
        result.status === "completed"
          ? "检测完成"
          : result.status === "failed"
            ? "检测失败"
            : "检测已提交",
      );
    },
  });
  const setDefault = useMutation({
    mutationFn: async (agentId: string) => {
      const current = await client.fetchQuery({
        ...queries.settings(),
        staleTime: 0,
      });
      return desktopApi.updateSettings(
        { default_agent_id: agentId },
        current.revision,
      );
    },
    onSuccess: (result) => {
      client.setQueryData(queries.settings().queryKey, result.settings);
      void client.invalidateQueries({ queryKey: ["agents"] });
      toast.success("默认智能体已保存");
    },
  });
  return (
    <div className="page">
      <header className="page-heading">
        <h1>跨机智能体</h1>
        <Button onClick={() => detect.mutate()} busy={detect.isPending}>
          {!detect.isPending && <RefreshCw size={15} />}
          检测本机智能体
        </Button>
      </header>
      {agents.isError && (
        <QueryError error={agents.error} retry={() => void agents.refetch()} />
      )}
      {agents.isPending ? (
        <Loading />
      ) : agents.data?.items.length ? (
        <div className="agent-grid">
          {agents.data.items.map((agent) => {
            const meta = AGENT_META[agent.agent_type];
            const isDefault = settings.data
              ? settings.data.default_agent_id === agent.agent_id
              : agent.is_default;
            const isAvailable =
              agent.status === "online" && agent.availability !== "unavailable";
            return (
              <article
                className={`surface agent-card agent-${agent.agent_type}`}
                key={agent.agent_id}
              >
                <header>
                  <span className="agent-icon">
                    {meta?.icon ?? <Bot size={32} strokeWidth={1.6} />}
                  </span>
                  <Badge
                    tone={
                      isAvailable
                        ? agent.availability === "busy"
                          ? "violet"
                          : "green"
                        : "neutral"
                    }
                    pulse={agent.availability === "busy"}
                  >
                    {isAvailable
                      ? agent.availability === "busy"
                        ? "执行中"
                        : "可用"
                      : "不可用"}
                  </Badge>
                </header>
                <h2>{agent.display_name}</h2>
                <p className="muted">{agent.capability_label}</p>
                <dl className="metadata">
                  <div>
                    <dt>版本</dt>
                    <dd>{agent.version || "—"}</dd>
                  </div>
                  <div>
                    <dt>最近响应</dt>
                    <dd title={formatDate(agent.last_heartbeat_at)}>
                      {formatRelativeTime(agent.last_heartbeat_at)}
                    </dd>
                  </div>
                  <div>
                    <dt>检测耗时</dt>
                    <dd>{agent.probe_latency_ms} ms</dd>
                  </div>
                </dl>
                {agent.current_task && (
                  <button
                    type="button"
                    className="agent-current-task inset"
                    onClick={() => openTask(agent.current_task!.task_id)}
                  >
                    <span>{agent.current_task.title}</span>
                    <ArrowUpRight size={17} />
                  </button>
                )}
                <footer>
                  {isDefault ? (
                    <span className="default-label">
                      <Check size={17} />
                      默认智能体
                    </span>
                  ) : (
                    <Button
                      disabled={!isAvailable || setDefault.isPending}
                      busy={
                        setDefault.isPending &&
                        setDefault.variables === agent.agent_id
                      }
                      onClick={() => setDefault.mutate(agent.agent_id)}
                    >
                      设为默认
                    </Button>
                  )}
                </footer>
              </article>
            );
          })}
        </div>
      ) : (
        !agents.isError && (
          <EmptyState
            title="尚未检测到智能体"
            icon={<Bot />}
            action={
              <Button onClick={() => detect.mutate()} busy={detect.isPending}>
                检测本机智能体
              </Button>
            }
          />
        )
      )}
      {detection && detection.results.some((result) => result.error) && (
        <section className="detection-results">
          <h2>检测结果</h2>
          {detection.results
            .filter((result) => result.error)
            .map((result) => (
              <div className="error-state" key={result.agent_type}>
                <strong>
                  {AGENT_META[result.agent_type]?.displayName ??
                    result.agent_type}
                </strong>
                <span>{result.error}</span>
              </div>
            ))}
        </section>
      )}
    </div>
  );
}
