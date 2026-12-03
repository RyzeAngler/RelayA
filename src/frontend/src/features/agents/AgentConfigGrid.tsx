import { Badge, CopyButton, EmptyState } from "../../components/ui";
import {
  adapterToneClass,
  supportsHubTask,
  supportsNativeTUI,
  supportsStudio,
  type AdapterSource,
  type AgentCatalogEntry,
} from "../../types/studio";

const sourceLabels: Record<AdapterSource, string> = {
  builtin: "内置",
  bundled: "随包插件",
  user: "外置插件",
  env: "环境插件",
};

function adapterStatus(agent: AgentCatalogEntry) {
  if (supportsStudio(agent)) return { label: "已就绪", tone: "green" as const };
  if (supportsHubTask(agent))
    return { label: "仅跨机任务", tone: "neutral" as const };
  return { label: "不可用", tone: "amber" as const };
}

function adapterCapabilities(agent: AgentCatalogEntry): string[] {
  const tags: string[] = [];
  if (supportsStudio(agent)) tags.push("本机协作");
  if (supportsNativeTUI(agent)) tags.push("原生终端");
  if (supportsHubTask(agent)) tags.push("跨机任务");
  if (agent.capabilities?.project_register) tags.push("项目登记");
  return tags;
}

export function AgentConfigGrid({
  agents,
  adapterDirs = [],
  diagnostics = [],
}: {
  agents: AgentCatalogEntry[];
  adapterDirs?: string[];
  diagnostics?: string[];
}) {
  if (!agents.length) {
    return (
      <div className="surface adapter-empty-panel">
        <EmptyState title="未发现本机 Agent" />
        <p className="muted adapter-empty-note">
          安装受支持的本机 CLI，或将符合 suxuan.adapter.v1
          协议的插件放入插件目录后点击「重新扫描」。
        </p>
      </div>
    );
  }
  return (
    <div className="adapter-catalog-block">
      <div className="studio-agent-grid">
        {agents.map((agent) => {
          const status = adapterStatus(agent);
          const source = agent.source ?? "builtin";
          const isExternal = source !== "builtin";
          const caps = adapterCapabilities(agent);
          return (
            <article
              className={`surface studio-agent-config agent-${agent.agent_type}`}
              key={agent.agent_type}
              data-source={source}
            >
              <header>
                <span
                  className={`agent-letter ${adapterToneClass(agent.agent_type)}`}
                  aria-hidden="true"
                >
                  {agent.display_name.slice(0, 1).toUpperCase()}
                </span>
                <div className="adapter-title-group">
                  <h2>{agent.display_name}</h2>
                  <span className="muted adapter-sub-meta">
                    <code>{agent.agent_type}</code>
                    {agent.version ? ` · ${agent.version}` : " · 版本未知"}
                  </span>
                </div>
                <Badge tone={status.tone}>{status.label}</Badge>
              </header>

              <div className="adapter-meta-row">
                <span
                  className={`adapter-source-pill ${isExternal ? "is-external" : ""}`}
                >
                  {sourceLabels[source]}
                  {isExternal && agent.plugin_version
                    ? ` v${agent.plugin_version}`
                    : ""}
                </span>
                {agent.protocol && agent.protocol !== "builtin" && (
                  <code className="adapter-protocol">{agent.protocol}</code>
                )}
              </div>

              <div className="adapter-path-bar inset">
                <code className="adapter-path-text" title={agent.executable}>
                  {agent.executable || "未检测到可执行文件"}
                </code>
                {agent.executable && (
                  <CopyButton value={agent.executable} label="复制路径" />
                )}
              </div>

              <div className="adapter-caps" aria-label="适配器能力">
                {caps.length > 0 ? (
                  caps.map((cap) => (
                    <span className="adapter-cap-tag" key={cap}>
                      {cap}
                    </span>
                  ))
                ) : (
                  <span className="muted">当前 CLI 版本不可用于执行</span>
                )}
              </div>

              {agent.visibility_boundary && (
                <p className="muted adapter-boundary">
                  {agent.visibility_boundary}
                </p>
              )}

              {agent.diagnostic && (
                <details className="agent-diagnostic">
                  <summary>查看诊断</summary>
                  <pre>{agent.diagnostic}</pre>
                </details>
              )}
            </article>
          );
        })}
      </div>
      {adapterDirs.length > 0 && (
        <div className="adapter-dirs-note muted">
          <span>插件扫描目录：</span>
          {adapterDirs.map((dir) => (
            <code key={dir}>{dir}</code>
          ))}
        </div>
      )}
      {diagnostics.length > 0 && (
        <details className="agent-diagnostic surface adapter-scan-diagnostics">
          <summary>插件扫描诊断（{diagnostics.length}）</summary>
          <pre>{diagnostics.join("\n")}</pre>
        </details>
      )}
    </div>
  );
}
