import { motion } from "motion/react";
import { GlassSelect } from "../../../components/GlassSelect";
import { AgentIcon } from "../AgentIcon";
import { useState } from "react";
import { supportsNativeTUI, type RoomAgent } from "../../../types/studio";
import { useQuery } from "@tanstack/react-query";
import { studioQueries } from "../../../api/studioQueries";
import { ExecutionLog } from "./ExecutionLog";
import "./execution.css";
import { useTerminalPane } from "./useTerminalPane";
import "@xterm/xterm/css/xterm.css";

export function TerminalWorkspace({
  agents,
  sessionID,
  onClose,
}: {
  agents: RoomAgent[];
  sessionID: string;
  onClose: () => void;
}) {
  const [attempt, setAttempt] = useState(0);
  const [agentID, selectAgent] = useState("");
  const agent = agents.find((item) => item.id === agentID) ?? agents[0];
  const catalog = useQuery(studioQueries.catalog());
  const canAttach =
    agent?.provider_session_id &&
    catalog.data?.agents.some(
      (entry) =>
        entry.agent_type === agent.agent_type && supportsNativeTUI(entry),
    );
  return (
    <motion.aside
      className="run-col"
      aria-label="运行窗口"
      initial={{ x: 8, opacity: 0 }}
      animate={{ x: 0, opacity: 1 }}
      exit={{ x: 8, opacity: 0 }}
    >
      <header className="run-head">
        <div style={{ display: "flex", alignItems: "center", gap: 6 }}>
          {agent && <AgentIcon type={agent.agent_type} size={14} />}
          <GlassSelect
            id="runSel"
            label="运行窗口成员"
            value={agent?.id ?? null}
            options={agents.map((item) => ({
              value: item.id,
              label: item.display_name,
            }))}
            disabled={!agent}
            onChange={selectAgent}
          />
          <span style={{ color: "#a1a1aa", fontSize: 11 }}>运行窗口</span>
        </div>
        <button
          id="btnCloseRun"
          type="button"
          aria-label="关闭运行窗口"
          onClick={onClose}
          style={{ color: "#a1a1aa" }}
        >
          ✕
        </button>
      </header>
      {catalog.isError && (
        <div role="alert">
          运行窗口能力读取失败{" "}
          <button onClick={() => void catalog.refetch()}>重试</button>
        </div>
      )}
      {agent &&
        (canAttach ? (
          <NativePane
            key={agent.id + ":" + agent.provider_session_id + ":" + attempt}
            agentID={agent.id}
            retry={() => setAttempt((current) => current + 1)}
          />
        ) : (
          <ExecutionLog sessionID={sessionID} agent={agent} />
        ))}
    </motion.aside>
  );
}
function NativePane({
  agentID,
  retry,
}: {
  agentID: string;
  retry: () => void;
}) {
  const { host, state } = useTerminalPane(agentID);
  return (
    <>
      {state.phase !== "connected" && (
        <div
          className="v3-terminal-status"
          role={state.phase === "error" ? "alert" : "status"}
        >
          {state.message || "正在连接运行窗口"}
          {(state.phase === "error" || state.phase === "exited") && (
            <button onClick={retry} type="button">
              重新连接
            </button>
          )}
        </div>
      )}
      <div className="v3-terminal-host" ref={host} data-phase={state.phase} />
    </>
  );
}
