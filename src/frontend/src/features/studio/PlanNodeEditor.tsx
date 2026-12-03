import { useState } from "react";
import { Button, Modal } from "../../components/ui";
import type { RoomAgent } from "../../types/studio";
import type { PlanNode } from "../../types/studioPlans";

function prerequisiteIDs(nodes: PlanNode[], direct: string[]) {
  const byID = new Map(nodes.map((node) => [node.id, node]));
  const visited = new Set<string>();
  const pending = [...direct];
  while (pending.length) {
    const id = pending.pop()!;
    if (visited.has(id)) continue;
    visited.add(id);
    pending.push(...(byID.get(id)?.depends_on ?? []));
  }
  return visited;
}

export function PlanNodeEditor({
  original,
  nodes,
  agents,
  maxRounds,
  apply,
  close,
}: {
  original: PlanNode;
  nodes: PlanNode[];
  agents: RoomAgent[];
  maxRounds: number;
  apply: (updated: PlanNode) => void;
  close: () => void;
}) {
  const [node, setNode] = useState(original);
  const dependencies = node.depends_on ?? [];
  const ancestors = prerequisiteIDs(nodes, dependencies);
  const candidates = nodes.filter((candidate) => candidate.id !== node.id);

  function changeAssignment(role: string, dependsOn: string[]) {
    const reachable = prerequisiteIDs(nodes, dependsOn);
    const policy = node.on_needs_fix;
    const returnTo =
      policy && reachable.has(policy.return_to_node_id)
        ? policy.return_to_node_id
        : dependsOn[0];
    const inputs = new Set(node.input_files ?? []);
    for (const candidate of candidates) {
      if (dependencies.includes(candidate.id) && !reachable.has(candidate.id)) {
        inputs.delete(candidate.output_file);
      }
      if (dependsOn.includes(candidate.id)) inputs.add(candidate.output_file);
    }
    setNode({
      ...node,
      role,
      depends_on: dependsOn,
      input_files: [...inputs],
      mode: role === "developer" ? node.mode : "read_only",
      on_needs_fix:
        role === "verifier" && returnTo
          ? {
              return_to_node_id: returnTo,
              max_rounds: Math.min(policy?.max_rounds ?? 1, maxRounds),
            }
          : undefined,
    });
  }

  return (
    <Modal
      open
      title={`编辑节点 · ${original.title}`}
      className="plan-node-editor"
      onClose={close}
    >
      <div className="plan-fields">
        <label>
          执行成员
          <select
            value={node.agent_id}
            onChange={(event) =>
              setNode({ ...node, agent_id: event.target.value })
            }
          >
            {agents.map((member) => (
              <option key={member.id} value={member.id}>
                {member.display_name}
              </option>
            ))}
          </select>
        </label>
        <label>
          角色
          <select
            value={node.role}
            onChange={(event) =>
              changeAssignment(event.target.value, dependencies)
            }
          >
            <option value="analyst">分析</option>
            <option value="developer">开发</option>
            <option value="verifier">核验</option>
            <option value="summarizer">总结</option>
          </select>
        </label>
        <label>
          工作区权限
          <select
            value={node.mode}
            onChange={(event) =>
              setNode({ ...node, mode: event.target.value as PlanNode["mode"] })
            }
          >
            <option value="read_only">只读</option>
            <option value="write_shared" disabled={node.role !== "developer"}>
              可写
            </option>
          </select>
        </label>
        <label className="plan-task">
          任务
          <textarea
            value={node.task}
            rows={3}
            onChange={(event) => setNode({ ...node, task: event.target.value })}
          />
        </label>
        {candidates.length > 0 && (
          <fieldset className="plan-task">
            <legend>等待这些节点完成</legend>
            {candidates.map((candidate) => (
              <label key={candidate.id}>
                <input
                  type="checkbox"
                  checked={dependencies.includes(candidate.id)}
                  disabled={prerequisiteIDs(
                    nodes,
                    candidate.depends_on ?? [],
                  ).has(node.id)}
                  onChange={(event) =>
                    changeAssignment(
                      node.role,
                      event.target.checked
                        ? [...dependencies, candidate.id]
                        : dependencies.filter((id) => id !== candidate.id),
                    )
                  }
                />
                {candidate.title}
              </label>
            ))}
          </fieldset>
        )}
        {node.on_needs_fix && (
          <label className="plan-task">
            需修订时交回（最多 {node.on_needs_fix.max_rounds} 轮）
            <select
              value={node.on_needs_fix.return_to_node_id}
              onChange={(event) =>
                setNode({
                  ...node,
                  on_needs_fix: {
                    return_to_node_id: event.target.value,
                    max_rounds: node.on_needs_fix!.max_rounds,
                  },
                })
              }
            >
              {candidates
                .filter((candidate) => ancestors.has(candidate.id))
                .map((candidate) => (
                  <option key={candidate.id} value={candidate.id}>
                    {candidate.title}
                  </option>
                ))}
            </select>
          </label>
        )}
      </div>
      <footer className="dialog-actions">
        <Button onClick={close}>取消编辑</Button>
        <Button
          variant="primary"
          disabled={!node.task.trim()}
          onClick={() => apply(node)}
        >
          完成编辑
        </Button>
      </footer>
    </Modal>
  );
}
