import { ChevronDown, GitBranch } from "lucide-react";
import { AnimatePresence, motion, useReducedMotion } from "motion/react";
import { GlassSelect } from "../../components/GlassSelect";
import { runStatus } from "../../api/runSnapshots";
import { useId, useState } from "react";
import type { RoomAgent, RoomMessage } from "../../types/studio";
import type { Run, Turn } from "../../types/studioRuns";
import { displayMentions } from "./composerModel";
import { AgentIcon } from "./AgentIcon";
import {
  cardHeight,
  cardWidth,
  layoutRun,
  turnLabels,
  turnSummary,
} from "./runGraph";
import "./dependency-view.css";

function duration(turn: Turn) {
  if (!turn.started_at || !turn.finished_at) return "";
  const seconds = Math.round(
    (Date.parse(turn.finished_at) - Date.parse(turn.started_at)) / 1000,
  );
  return Number.isFinite(seconds) && seconds >= 0 ? ` · ${seconds} 秒` : "";
}

export function DependencyView({
  runs,
  agents,
  messages,
}: {
  runs: Run[];
  agents: RoomAgent[];
  messages: Map<string, RoomMessage>;
}) {
  const [selected, setSelected] = useState("");
  const [open, setOpen] = useState(false);
  const reduceMotion = useReducedMotion();
  const marker = useId();
  const run = runs.find((r) => r.id === selected) ?? runs[0];
  if (!run) return null;
  const status = runStatus(run);
  const members = new Map(agents.map((agent) => [agent.id, agent]));
  const turns = new Map(run.turns.map((turn) => [turn.id, turn]));
  const activeTurns = run.turns.filter((turn) =>
    ["running", "queued", "failed"].includes(turn.status),
  );
  const graph = open ? layoutRun(run) : null;
  const runName = (r: Run) =>
    displayMentions(
      messages.get(r.trigger_msg_id)?.content_markdown ?? "",
      false,
    )
      .trim()
      .slice(0, 80) || new Date(r.created_at).toLocaleString();
  const done = run.turns.filter((t) =>
    ["failed", "skipped", "cancelled", "completed"].includes(t.status),
  ).length;
  return (
    <>
      <div className="dependency-bar" aria-label="运行依赖">
        <motion.button
          whileTap={{ scale: 0.98 }}
          type="button"
          className="chip-btn dependency-toggle"
          aria-expanded={open}
          onClick={() => setOpen(!open)}
        >
          <GitBranch size={14} /> 运行依赖 <ChevronDown size={13} />
        </motion.button>
        {runs.length > 1 && (
          <GlassSelect
            label="选择运行"
            value={run.id}
            options={runs.map((item) => ({
              value: item.id,
              label: runName(item),
            }))}
            onChange={setSelected}
          />
        )}
        {activeTurns.length > 0 && (
          <span className="dependency-active">
            {activeTurns
              .map(
                (turn) =>
                  (members.get(turn.agent_id)?.display_name ?? turn.agent_id) +
                  " " +
                  turnLabels[turn.status],
              )
              .join(" · ")}
          </span>
        )}
        <span className="dependency-progress" data-status={status}>
          {turnLabels[status]} · {done}/{run.turns.length}
        </span>
      </div>
      <AnimatePresence>
        {graph && (
          <motion.section
            className="dependency-viewport"
            aria-label="轮次依赖图"
            initial={{ height: 0, opacity: 0 }}
            animate={{ height: "auto", opacity: 1 }}
            exit={{ height: 0, opacity: 0 }}
            transition={reduceMotion ? { duration: 0 } : undefined}
          >
            <div
              className="dependency-track"
              style={{ width: graph.width, height: graph.height }}
            >
              <svg aria-hidden="true" width={graph.width} height={graph.height}>
                <defs>
                  <marker
                    id={marker}
                    markerWidth="6"
                    markerHeight="6"
                    refX="6"
                    refY="3"
                    orient="auto"
                  >
                    <path d="M0 0L6 3L0 6Z" fill="currentColor" />
                  </marker>
                </defs>
                {run.edges.map(({ from_turn_id: from, to_turn_id: to }) => {
                  const a = graph.positions.get(from)!,
                    b = graph.positions.get(to)!;
                  const targetTurn = turns.get(to);
                  const activeEdge = targetTurn?.status === "running";
                  const start = a.x + cardWidth,
                    end = b.x,
                    mid = (start + end) / 2,
                    sy = a.y + cardHeight / 2,
                    ey = b.y + cardHeight / 2;
                  return (
                    <path
                      key={from + "/" + to}
                      className={activeEdge ? "dep-edge-flow" : undefined}
                      d={`M${start},${sy} C${mid},${sy} ${mid},${ey} ${end},${ey}`}
                      stroke={activeEdge ? "var(--accent)" : "currentColor"}
                      strokeWidth={activeEdge ? 1.6 : 1.25}
                      fill="none"
                      markerEnd={`url(#${marker})`}
                    />
                  );
                })}
              </svg>
              {run.turns.map((turn) => {
                const p = graph.positions.get(turn.id)!;
                const member = members.get(turn.agent_id);
                const blocker = turn.blocked_by && turns.get(turn.blocked_by);
                const reason = blocker
                  ? "上游轮次：" +
                    (blocker.title ||
                      members.get(blocker.agent_id)?.display_name ||
                      blocker.id)
                  : turn.error_text;
                return (
                  <button
                    key={turn.id}
                    type="button"
                    className="dependency-turn"
                    data-status={turn.status}
                    data-turn-id={turn.id}
                    style={{
                      left: p.x,
                      top: p.y,
                      width: cardWidth,
                      height: cardHeight,
                    }}
                    title={[
                      displayMentions(turn.task, false),
                      reason,
                      "定位到回复",
                    ]
                      .filter(Boolean)
                      .join("\n")}
                    onClick={() => {
                      const el = document.getElementById(
                        "message-" + turn.message_id,
                      );
                      el?.focus({ preventScroll: true });
                      el?.scrollIntoView({ block: "nearest" });
                    }}
                  >
                    <strong>
                      {member && (
                        <AgentIcon size={14} type={member.agent_type} />
                      )}{" "}
                      {member?.display_name || turn.agent_id}
                    </strong>
                    <span>{turnSummary(turn, member?.display_name)}</span>
                    <small>
                      {turn.status === "running" && (
                        <i className="turn-status-pulse" aria-hidden />
                      )}
                      {turnLabels[turn.status]}
                      {duration(turn)}
                    </small>
                  </button>
                );
              })}
            </div>
          </motion.section>
        )}
      </AnimatePresence>
    </>
  );
}
