import { useId, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  Check,
  ChevronRight,
  CircleAlert,
  CircleDot,
  Clock3,
  FileText,
  ListEnd,
  Pencil,
  RotateCcw,
  ShieldCheck,
} from "lucide-react";
import { Loading, QueryError } from "../../components/ui";
import type { PlanNode } from "../../types/studioPlans";
import { AgentIcon } from "./AgentIcon";
import { MessageContent } from "./MessageContent";
import { displayMentions } from "./composerModel";
import {
  artifactAvailability,
  splitArtifactDocument,
  hasArtifactReceipt,
  planArtifactQuery,
  type PlanArtifact,
} from "./planArtifacts";
import { usePlanTaskView, type TaskPort } from "./PlanTaskView";
import "./plan-task-card.css";

export { PlanTaskView } from "./PlanTaskView";

const status = {
  pending: { label: "等待依赖", icon: Clock3 },
  ready: { label: "已排队", icon: Clock3 },
  running: { label: "执行中", icon: CircleDot },
  completed: { label: "已完成", icon: Check },
  failed: { label: "失败", icon: CircleAlert },
  blocked: { label: "需处理", icon: CircleAlert },
  skipped: { label: "已跳过", icon: ListEnd },
};
const verdicts: Record<string, string> = {
  done: "已交付",
  pass: "通过",
  needs_fix: "需修订",
  blocked: "受阻",
};
function Port({
  node,
  side,
  hint,
  children,
}: {
  node: PlanNode;
  side: TaskPort;
  hint: string;
  children: ReactNode;
}) {
  const { expanded, toggle } = usePlanTaskView();
  const key = node.id + ":" + side;
  const open = expanded.has(key);
  const id = useId();
  const label = side === "input" ? "输入" : "输出";
  return (
    <div className="plan-port">
      <button
        className="plan-port-toggle"
        type="button"
        aria-label={node.title + "的" + label}
        aria-expanded={open}
        aria-controls={id}
        data-plan-port={side}
        onClick={() => toggle(key)}
      >
        <ChevronRight size={14} aria-hidden="true" />
        <strong>{label}</strong>
        <span>{hint}</span>
      </button>
      <div id={id} className="plan-port-content" hidden={!open}>
        {open && children}
      </div>
    </div>
  );
}

function ArtifactLink({ artifact }: { artifact: PlanArtifact }) {
  const { preview } = usePlanTaskView();
  const path = artifact.node.output_file;
  return (
    <button
      type="button"
      className="plan-file-link"
      title={path}
      data-artifact-path={path}
      onClick={() => preview(artifact)}
    >
      <FileText size={14} aria-hidden="true" />
      <span>{path.split("/").pop()}</span>
    </button>
  );
}

function ArtifactExcerpt({ artifact }: { artifact: PlanArtifact }) {
  const result = useQuery(planArtifactQuery(artifact));
  if (result.isPending) return <Loading label="正在读取产物" />;
  if (result.isError)
    return (
      <QueryError error={result.error} retry={() => void result.refetch()} />
    );
  const { body: content } = splitArtifactDocument(result.data.content);
  return (
    <div className="plan-artifact-excerpt">
      <MessageContent
        content={content.slice(0, 320) + (content.length > 320 ? "…" : "")}
      />
    </div>
  );
}

function InputFile({ path }: { path: string }) {
  const { artifacts, agents } = usePlanTaskView();
  const producer = artifacts.get(path.toLowerCase());
  if (!producer)
    return (
      <li>
        <span className="plan-file-path">{path}</span>
      </li>
    );
  const { node } = producer;
  const availability = artifactAvailability(producer.plan, node);
  return (
    <li>
      {availability === "delivered" ? (
        <ArtifactLink artifact={producer} />
      ) : (
        <span className="plan-file-path">{path}</span>
      )}
      <small>
        {agents.get(node.agent_id)?.display_name ?? node.agent_id} ·{" "}
        {node.title}
        {availability !== "delivered" &&
          (availability === "unavailable" ? " · 未交付" : " · 待交付")}
      </small>
    </li>
  );
}

function NodeOutput({ node }: { node: PlanNode }) {
  const { plan } = usePlanTaskView();
  if (hasArtifactReceipt(node)) {
    const artifact = { plan, node };
    return (
      <>
        {node.verdict && (
          <p>
            {node.role === "verifier" ? "核验结论" : "交付结果"} ·{" "}
            {verdicts[node.verdict] ?? node.verdict}
          </p>
        )}
        <ArtifactExcerpt artifact={artifact} />
        <ArtifactLink artifact={artifact} />
      </>
    );
  }
  const ended = artifactAvailability(plan, node) === "unavailable";
  return (
    <>
      <p>
        {ended
          ? "此节点没有已提交的产物。"
          : node.status === "running"
            ? "执行中，尚未提交产物。"
            : "此步骤完成后会在这里显示产物。"}
      </p>
      {node.output_file && (
        <small className="plan-file-path">预期文件 · {node.output_file}</small>
      )}
    </>
  );
}

interface PlanTaskCardProps {
  node: PlanNode;
  nodes: PlanNode[];
  sourceMessage?: string;
  onEdit?: () => void;
  intervention?: ReactNode;
}
export function PlanTaskCard({
  node,
  nodes,
  sourceMessage,
  onEdit,
  intervention,
}: PlanTaskCardProps) {
  const { plan, agents, artifacts } = usePlanTaskView();
  const member = agents.get(node.agent_id);
  const displayName = member?.display_name ?? node.agent_id;
  const dependencies = (node.depends_on ?? []).map(
    (id) => nodes.find((item) => item.id === id)?.title ?? id,
  );
  const inputFiles = [...new Set(node.input_files ?? [])];
  const pendingCount = inputFiles.filter((path) => {
    const producer = artifacts.get(path.toLowerCase());
    return (
      producer &&
      artifactAvailability(producer.plan, producer.node) === "waiting"
    );
  }).length;
  const inputHint = inputFiles.length
    ? `${inputFiles.length} 份引用${pendingCount ? ` · ${pendingCount} 份待交付` : ""}`
    : "任务说明";
  const outputHint = {
    delivered: "1 份产物",
    waiting: "待生成",
    unavailable: "未交付",
  }[artifactAvailability(plan, node)];
  const state = status[node.status];
  const StatusIcon = state.icon;
  const returned = node.verdict === "needs_fix";
  const target =
    node.on_needs_fix &&
    nodes.find((item) => item.id === node.on_needs_fix?.return_to_node_id);
  return (
    <article
      className="plan-task-card nodrag nopan"
      data-plan-node={node.id}
      data-status={node.status}
      aria-label={displayName + " · " + node.title}
    >
      <div className="plan-task-heading">
        <div className="plan-task-identity">
          <span className="plan-task-member">
            <AgentIcon type={member?.agent_type} />
            <strong title={member?.agent_type}>{displayName}</strong>
          </span>
          <span
            className="plan-task-state"
            data-tone={returned ? "revise" : node.status}
          >
            <StatusIcon size={12} aria-hidden="true" />
            {plan.status === "draft" && node.status === "pending"
              ? "待确认"
              : state.label}
          </span>
        </div>
        <div className="plan-task-title">
          <span className="plan-step-index">
            {String(
              nodes.findIndex((item) => item.id === node.id) + 1,
            ).padStart(2, "0")}
          </span>
          <h3>{node.title}</h3>
          {onEdit && (
            <button
              type="button"
              className="plan-task-edit"
              onClick={onEdit}
              title="编辑节点"
              aria-label={"编辑节点 · " + node.title}
            >
              <Pencil size={14} />
            </button>
          )}
        </div>
        {(node.round > 0 || returned) && (
          <div className="plan-task-outcome">
            {node.round > 0 && (
              <span>
                <RotateCcw size={12} />第 {node.round} 轮修订
              </span>
            )}
            {returned && (
              <span>
                <ShieldCheck size={12} />
                核验需修订
              </span>
            )}
          </div>
        )}
      </div>
      <Port node={node} side="input" hint={inputHint}>
        <p className="plan-task-instruction">{node.task}</p>
        {!!dependencies.length && (
          <small>前置步骤 · {dependencies.join("、")}</small>
        )}
        {!dependencies.length && sourceMessage && (
          <details className="plan-origin">
            <summary>用户原消息</summary>
            <MessageContent content={displayMentions(sourceMessage)} />
          </details>
        )}
        {inputFiles.length > 0 && (
          <ul className="plan-file-list">
            {inputFiles.map((path) => (
              <InputFile key={path} path={path} />
            ))}
          </ul>
        )}
        {node.on_needs_fix && (
          <small>
            需修订时交回 {target?.title ?? node.on_needs_fix.return_to_node_id}
            ，最多 {node.on_needs_fix.max_rounds} 轮
          </small>
        )}
        <small>
          工作区权限 · {node.mode === "read_only" ? "只读" : "可写"}
        </small>
      </Port>
      <Port node={node} side="output" hint={outputHint}>
        <NodeOutput node={node} />
      </Port>
      {node.error_text && (
        <p className="plan-task-error" role="alert">
          {node.error_text}
        </p>
      )}
      {intervention}
    </article>
  );
}
