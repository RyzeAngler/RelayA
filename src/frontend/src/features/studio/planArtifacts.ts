import { queryOptions } from "@tanstack/react-query";
import { studioPlans } from "../../api/studioPlans";
import type { ExecutionPlan, PlanNode } from "../../types/studioPlans";

export interface PlanArtifact {
  plan: ExecutionPlan;
  node: PlanNode;
  path?: string;
  sha256?: string;
}

export function hasArtifactReceipt(node: PlanNode) {
  return Boolean(
    node.deliveries?.length ||
      (node.output_file && node.message_id && node.verdict),
  );
}

export function nodeArtifacts(
  plan: ExecutionPlan,
  node: PlanNode,
): PlanArtifact[] {
  if (node.deliveries?.length)
    return node.deliveries.map((ref) => ({
      plan,
      node,
      path: ref.path,
      sha256: ref.sha256,
    }));
  if (node.outputs?.length)
    return node.outputs.map((spec) => ({ plan, node, path: spec.path }));
  return node.output_file ? [{ plan, node }] : [];
}

export function artifactPath(artifact: PlanArtifact) {
  return artifact.path ?? artifact.node.output_file;
}

export function isRawArtifact(artifact: PlanArtifact) {
  const path = artifactPath(artifact);
  const format = artifact.node.outputs?.find(
    (spec) => spec.path === path,
  )?.format;
  return (
    format === "raw" ||
    format === "json" ||
    (!format && path.toLowerCase().endsWith(".json"))
  );
}

export function artifactAvailability(plan: ExecutionPlan, node: PlanNode) {
  if (hasArtifactReceipt(node)) return "delivered";
  if (
    plan.status !== "canceled" &&
    ["pending", "ready", "running"].includes(node.status)
  )
    return "waiting";
  return "unavailable";
}

export function indexPlanArtifacts(
  plan: ExecutionPlan,
  sessionPlans: ExecutionPlan[],
) {
  const byPath = new Map<string, PlanArtifact>();
  for (const earlier of sessionPlans) {
    if (
      earlier.room_id !== plan.room_id ||
      earlier.session_id !== plan.session_id ||
      earlier.plan_seq >= plan.plan_seq
    )
      continue;
    for (const node of earlier.nodes) {
      if (hasArtifactReceipt(node))
        for (const artifact of nodeArtifacts(earlier, node))
          byPath.set(artifactPath(artifact).toLowerCase(), artifact);
    }
  }
  // A dependency on a producer in this plan remains pending until that producer delivers.
  for (const node of plan.nodes) {
    for (const artifact of nodeArtifacts(plan, node))
      byPath.set(artifactPath(artifact).toLowerCase(), artifact);
  }
  return byPath;
}

export function planArtifactQuery({ plan, node, path, sha256 }: PlanArtifact) {
  return queryOptions({
    queryKey: [
      "studio",
      "artifact",
      plan.room_id,
      plan.session_id,
      plan.id,
      node.id,
      path ?? node.output_file,
      sha256,
      node.message_id,
    ],
    queryFn: ({ signal }) => studioPlans.artifact(plan, node, signal, path),
    staleTime: Infinity,
    retry: false,
  });
}

export function splitArtifactDocument(content: string) {
  const header = /^---\r?\n[\s\S]*?\r?\n---(?:\r?\n|$)/.exec(content);
  const metadata = header?.[0].trimEnd() ?? "";
  const body = content.slice(header?.[0].length ?? 0).trim();
  // Older Codex deliveries sometimes joined one line of commentary to a second
  // receipt. Only fold that block when it identifies this same node and verdict.
  const embedded =
    /^[^\r\n]*?---\r?\n(session_id: [^\r\n]+\r?\nplan_seq: [^\r\n]+\r?\nnode_id: [^\r\n]+\r?\nagent: [^\r\n]+\r?\nrole: [^\r\n]+\r?\nverdict: [^\r\n]+)\r?\n---(?:\r?\n|$)/.exec(
      body,
    );
  if (
    embedded &&
    metadata &&
    embedded[1]
      .split(/\r?\n/)
      .filter((line) => !line.startsWith("agent: "))
      .every((line) => metadata.split(/\r?\n/).includes(line))
  ) {
    return {
      metadata: metadata + "\n\n" + embedded[0].trimEnd(),
      body: body.slice(embedded[0].length).trimStart(),
    };
  }
  return { metadata, body };
}
