import { useId, useState, type ReactNode } from "react";
import { useMutation, useQueryClient, useQuery } from "@tanstack/react-query";
import { studioPlans } from "../../api/studioPlans";
import { studioQueries } from "../../api/studioQueries";
import { FileText } from "lucide-react";
import { Loading, QueryError } from "../../components/ui";
import type { ExecutionPlan, PlanNode } from "../../types/studioPlans";
import { AgentIcon } from "./AgentIcon";
import { MessageContent } from "./MessageContent";
import { displayMentions } from "./composerModel";
import {
  artifactAvailability,
  nodeArtifacts,
  artifactPath,
  isRawArtifact,
  splitArtifactDocument,
  hasArtifactReceipt,
  planArtifactQuery,
  type PlanArtifact,
} from "./planArtifacts";
import { usePlanTaskView, type TaskPort } from "./PlanTaskView";
import "./plan-task-card.css";

export { PlanTaskView } from "./PlanTaskView";

const statusLabels: Record<PlanNode["status"], string> = {
  pending: "等待依赖",
  ready: "已排队",
  running: "执行中",
  completed: "已完成",
  failed: "失败",
  blocked: "需处理",
  skipped: "已跳过",
};
export function nodeStatusLabel(
  status: PlanNode["status"],
  planStatus: ExecutionPlan["status"],
) {
  return status === "pending" && planStatus === "draft"
    ? "待确认"
    : statusLabels[status];
}
const verdicts: Record<string, string> = {
  done: "已交付",
  pass: "通过",
  needs_fix: "需修订",
  blocked: "受阻",
};
function Port({
  node,
  side,
  children,
}: {
  node: PlanNode;
  side: TaskPort;
  children: ReactNode;
}) {
  const { expanded, toggle } = usePlanTaskView();
  const key = node.id + ":" + side;
  const open = expanded.has(key);
  const id = useId();
  const label = side === "input" ? "输入" : "输出";
  return (
    <div>
      <button
        className="dag-sec-btn"
        type="button"
        aria-label={node.title + "的" + label}
        aria-expanded={open}
        aria-controls={id}
        data-plan-port={side}
        onClick={() => toggle(key)}
      >
        <span>▾ {label}</span>
        <span>点击展开/收起</span>
      </button>
      <div
        id={id}
        className={`dag-sec-content ${open ? "" : "collapsed"}`}
        hidden={!open}
      >
        {open && children}
      </div>
    </div>
  );
}

function ArtifactLink({ artifact }: { artifact: PlanArtifact }) {
  const { preview } = usePlanTaskView();
  const path = artifactPath(artifact);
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
  if (isRawArtifact(artifact))
    return (
      <pre className="artifact-raw">
        {result.data.content.slice(0, 320)}
        {result.data.content.length > 320 ? "…" : ""}
      </pre>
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
    const artifacts = nodeArtifacts(plan, node);
    return (
      <>
        {node.verdict && (
          <p>
            {node.role === "verifier" ? "核验结论" : "交付结果"} ·{" "}
            {verdicts[node.verdict] ?? node.verdict}
          </p>
        )}
        {artifacts.length === 1 && <ArtifactExcerpt artifact={artifacts[0]} />}
        {artifacts.map((file) => (
          <ArtifactLink key={artifactPath(file)} artifact={file} />
        ))}
      </>
    );
  }
  if (
    node.status === "completed" &&
    ["auto", "chat"].includes(node.delivery_mode ?? "")
  )
    return <p>回复已显示在聊天中。</p>;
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

function ResolveDelivery({
  plan,
  node,
}: {
  plan: ExecutionPlan;
  node: PlanNode;
}) {
  const cache = useQueryClient();
  const [paths, setPaths] = useState<string[]>([]);
  const resolve = useMutation({
    mutationFn: (action: "retry" | "recheck") =>
      studioPlans.resolve(plan, node, action, paths),
    onSuccess: () =>
      cache.invalidateQueries({
        queryKey: studioQueries.plans(plan.room_id, plan.session_id).queryKey,
      }),
  });
  const choose =
    !!node.native_completed &&
    !node.outputs?.length &&
    !!node.candidates?.length;
  return (
    <fieldset disabled={resolve.isPending}>
      <legend>处理本轮交付</legend>
      {choose &&
        node.candidates?.map((p) => (
          <label key={p}>
            <input
              type="checkbox"
              checked={paths.includes(p)}
              onChange={(e) =>
                setPaths(
                  e.target.checked
                    ? [...paths, p]
                    : paths.filter((x) => x !== p),
                )
              }
            />
            {p}
          </label>
        ))}
      {node.native_completed && (!!node.outputs?.length || choose) && (
        <button
          disabled={choose && !paths.length}
          onClick={() => resolve.mutate("recheck")}
        >
          重新检查文件
        </button>
      )}
      <button onClick={() => resolve.mutate("retry")}>让成员重新执行</button>
      {resolve.isError && <p role="alert">{resolve.error.message}</p>}
    </fieldset>
  );
}

interface PlanTaskCardProps {
  node: PlanNode;
  nodes: PlanNode[];
  sourceMessage?: string;
}
export function PlanTaskCard({
  node,
  nodes,
  sourceMessage,
}: PlanTaskCardProps) {
  const { plan, agents } = usePlanTaskView();
  const member = agents.get(node.agent_id);
  const displayName = member?.display_name ?? node.agent_id;
  const dependencies = (node.depends_on ?? []).map(
    (id) => nodes.find((item) => item.id === id)?.title ?? id,
  );
  const inputFiles = [...new Set(node.input_files ?? [])];
  const target =
    node.on_needs_fix &&
    nodes.find((item) => item.id === node.on_needs_fix?.return_to_node_id);
  return (
    <article
      className="dag-node nodrag nopan"
      data-plan-node={node.id}
      data-status={node.status}
      aria-label={displayName + " · " + node.title}
    >
      <div>
        <div className="dag-member-row">
          <span className="plan-task-member">
            <AgentIcon type={member?.agent_type} size={16} />
            <strong>{displayName}</strong>
          </span>
          <span
            className={`badge ${node.status === "completed" ? "ok" : "info"}`}
          >
            {nodeStatusLabel(node.status, plan.status)}
          </span>
        </div>
        <div className="dag-task-title">
          <span className="mono">
            {String(
              nodes.findIndex((entry) => entry.id === node.id) + 1,
            ).padStart(2, "0")}
          </span>
          {node.title}
        </div>
      </div>
      <Port node={node} side="input">
        {node.round > 0 && <small>第 {node.round} 轮修订</small>}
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
      </Port>
      <Port node={node} side="output">
        <NodeOutput node={node} />
      </Port>
      {node.error_text && (
        <p className="plan-task-error" role="alert">
          {node.error_text}
        </p>
      )}
      {plan.status === "paused" &&
        node.delivery_mode &&
        (node.status === "failed" || node.status === "blocked") && (
          <ResolveDelivery node={node} plan={plan} />
        )}
    </article>
  );
}
