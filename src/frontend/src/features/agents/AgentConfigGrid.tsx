import { useState, type PointerEvent } from "react";
import { studioApi } from "../../api/studioApi";
import { EmptyState } from "../../components/ui";
import {
  supportsStudio,
  supportsHubTask,
  type AgentCatalogEntry,
} from "../../types/studio";
import { AgentIcon, agentPalette } from "../studio/AgentIcon";

function tiltCard(event: PointerEvent<HTMLDivElement>) {
  if (
    event.pointerType !== "mouse" ||
    window.matchMedia("(prefers-reduced-motion: reduce)").matches
  )
    return;
  const card = event.currentTarget;
  const { left, top, width, height } = card.getBoundingClientRect();
  const x = (event.clientX - left) / width - 0.5;
  const y = (event.clientY - top) / height - 0.5;
  card.style.transform = `rotateY(${(x * 7).toFixed(2)}deg) rotateX(${(-y * 7).toFixed(2)}deg) translateY(-3px)`;
}

function AgentCard({ agent }: { agent: AgentCatalogEntry }) {
  const ready = supportsStudio(agent) || supportsHubTask(agent);
  const [pending, setPending] = useState(false);
  const [status, setStatus] = useState({ text: "未检查更新", warn: false });
  async function check() {
    setPending(true);
    try {
      const result = await studioApi.checkRelease(agent.agent_type);
      const labels = {
        available: `发现新版本 ${result.latest}`,
        current: "已是最新版本",
        ahead: "本机版本高于发布版本",
        version_unknown: "无法识别本机版本",
        source_unknown: "暂无可验证的发布源",
      };
      setStatus({
        text: labels[result.status],
        warn: result.status === "available",
      });
    } catch (error) {
      setStatus({
        text: error instanceof Error ? error.message : "检查更新失败",
        warn: true,
      });
    } finally {
      setPending(false);
    }
  }
  return (
    <div
      className="agent-3d-card studio-agent-config"
      data-tilt="1"
      onPointerMove={tiltCard}
      onPointerLeave={(event) =>
        event.currentTarget.style.removeProperty("transform")
      }
    >
      <div
        className="aura"
        style={{ background: agentPalette(agent.agent_type).color }}
      />
      <div className="agent-3d-top">
        <div className="agent-3d-identity">
          <div className="agent-3d-pedestal">
            <AgentIcon type={agent.agent_type} size={28} />
          </div>
          <div>
            <div className="agent-3d-name">
              {agent.display_name || agent.agent_type}
            </div>
            {agent.version && (
              <div className="mono agent-3d-version">
                {/^\d/.test(agent.version) ? "v" : ""}
                {agent.version}
              </div>
            )}
          </div>
        </div>
        <span className={`badge ${ready ? "ok" : "warn"}`}>
          ● {ready ? "已就绪" : "不可用"}
        </span>
      </div>
      <div className="agent-3d-path" title={agent.executable}>
        {agent.executable}
      </div>
      <div className="agent-3d-foot">
        <span
          className="mono"
          role="status"
          style={{
            fontSize: 11,
            color: status.warn ? "var(--warn)" : "var(--text-muted)",
          }}
        >
          {status.text}
        </span>
        <button
          className="btn-secondary"
          type="button"
          onClick={() => void check()}
          disabled={pending}
          aria-busy={pending}
          data-chk-upd={agent.agent_type}
        >
          {pending ? "检查中…" : "检查更新"}
        </button>
      </div>
    </div>
  );
}

export function isInstalledAgent(agent: AgentCatalogEntry) {
  return Boolean(agent.executable?.trim());
}

export function AgentConfigGrid({ agents }: { agents: AgentCatalogEntry[] }) {
  const installed = agents.filter(isInstalledAgent);
  return installed.length ? (
    <div className="agents-3d-grid studio-agent-grid">
      {installed.map((agent) => (
        <AgentCard
          key={`${agent.agent_type}:${agent.executable}:${agent.version}`}
          agent={agent}
        />
      ))}
    </div>
  ) : (
    <EmptyState title="未发现本机智能体" />
  );
}
