import { useState, type CSSProperties } from "react";
import {
  List,
  PanelBottomDashed,
  RefreshCw,
  TerminalSquare,
  X,
} from "lucide-react";
import { SplitDivider } from "../../../components/SplitDivider";
import { supportsNativeTUI, type RoomAgent } from "../../../types/studio";
import { useQuery } from "@tanstack/react-query";
import { studioQueries } from "../../../api/studioQueries";
import { ExecutionLog } from "./ExecutionLog";
import "./execution.css";
import { useTerminalPane } from "./useTerminalPane";
import "@xterm/xterm/css/xterm.css";

type AgentSlots = [string, string];

export function TerminalWorkspace({
  agents,
  sessionID,
  onClose,
}: {
  agents: RoomAgent[];
  sessionID: string;
  onClose: () => void;
}) {
  const [slots, setSlots] = useState<AgentSlots>(["", ""]);
  const [split, setSplit] = useState(false);
  const [topHeight, setTopHeight] = useState(50);
  const first = agents.find((agent) => agent.id === slots[0]) ?? agents[0];
  const remainder = agents.filter((agent) => agent.id !== first?.id);
  const second = split
    ? (remainder.find((agent) => agent.id === slots[1]) ?? remainder[0])
    : undefined;
  const closeFirst = () => {
    if (!second) return onClose();
    setSlots([second.id, ""]);
    setSplit(false);
  };
  return (
    <section className="v3-terminal-view" aria-label="内嵌终端">
      <div
        className="v3-terminal-grid"
        data-dual={Boolean(second)}
        style={{ "--terminal-top": `${topHeight}%` } as CSSProperties}
      >
        {first ? (
          <TerminalPane
            key={first.id}
            sessionID={sessionID}
            index={1}
            agent={first}
            agents={agents.filter((item) => item.id !== second?.id)}
            choose={(id) => setSlots([id, second?.id ?? ""])}
            onSplit={
              agents.length > 1 && !second
                ? () => {
                    setTopHeight(50);
                    setSplit(true);
                  }
                : undefined
            }
            onClose={closeFirst}
          />
        ) : (
          <div className="v3-terminal-pane-head">
            <span>请先在会话配置中添加成员</span>
            <TerminalButton label="关闭终端栏" onClick={onClose} icon={X} />
          </div>
        )}
        {second && (
          <SplitDivider
            key="split"
            orientation="horizontal"
            value={topHeight}
            onChange={setTopHeight}
            label="调整上下终端高度"
          />
        )}
        {second && (
          <TerminalPane
            key={second.id}
            sessionID={sessionID}
            index={2}
            agent={second}
            agents={remainder}
            choose={(id) => setSlots([first?.id ?? "", id])}
            onClose={() => setSplit(false)}
          />
        )}
      </div>
    </section>
  );
}

function TerminalPane({
  agent,
  agents,
  sessionID,
  index,
  choose,
  onSplit,
  onClose,
}: {
  agent: RoomAgent;
  agents: RoomAgent[];
  sessionID: string;
  index: number;
  choose: (id: string) => void;
  onSplit?: () => void;
  onClose: () => void;
}) {
  const catalog = useQuery(studioQueries.catalog());
  const [recordsOnly, setRecordsOnly] = useState(false);
  const [connection, setConnection] = useState(0);
  const canAttach = Boolean(
    agent.provider_session_id &&
      catalog.data?.agents?.some(
        (entry) =>
          entry.agent_type === agent.agent_type && supportsNativeTUI(entry),
      ),
  );
  const native = canAttach && !recordsOnly;
  return (
    <article className="v3-terminal-pane" aria-label={`终端窗格 ${index}`}>
      <div className="v3-terminal-pane-head">
        <span
          className="v3-terminal-dot"
          data-phase={agent.turn_status}
          aria-hidden
        />
        <select
          aria-label={`窗格 ${index} 智能体`}
          value={agent.id}
          onChange={(event) => choose(event.target.value)}
        >
          {agents.map((item) => (
            <option key={item.id} value={item.id}>
              {item.display_name}
            </option>
          ))}
        </select>
        <span className="execution-mode">
          {native ? "原生 TUI" : "执行记录"}
        </span>
        <div className="v3-terminal-actions">
          {canAttach && (
            <TerminalButton
              label={native ? "查看执行记录" : "查看原生 TUI"}
              icon={native ? List : TerminalSquare}
              onClick={() => setRecordsOnly(native)}
            />
          )}
          {onSplit && (
            <TerminalButton
              label="上下二分终端"
              icon={PanelBottomDashed}
              onClick={onSplit}
            />
          )}
          {native && (
            <TerminalButton
              label="重连终端"
              icon={RefreshCw}
              onClick={() => setConnection((value) => value + 1)}
            />
          )}
          <TerminalButton label="关闭终端窗格" onClick={onClose} icon={X} />
        </div>
      </div>
      {catalog.isError && (
        <div className="v3-terminal-status" role="alert">
          终端能力读取失败{" "}
          <button onClick={() => void catalog.refetch()}>重试</button>
        </div>
      )}
      {native ? (
        <NativePane
          key={agent.provider_session_id + ":" + connection}
          agentID={agent.id}
        />
      ) : (
        <ExecutionLog sessionID={sessionID} agent={agent} />
      )}
    </article>
  );
}

function NativePane({ agentID }: { agentID: string }) {
  const { host, state } = useTerminalPane(agentID);
  return (
    <>
      {state.phase !== "connected" && (
        <div
          className="v3-terminal-status"
          role={state.phase === "error" ? "alert" : "status"}
        >
          {state.message || "正在连接原生终端"}
        </div>
      )}
      <div className="v3-terminal-host" ref={host} data-phase={state.phase} />
    </>
  );
}

function TerminalButton({
  label,
  icon: Icon,
  onClick,
  disabled,
}: {
  label: string;
  icon: typeof X;
  onClick: () => void;
  disabled?: boolean;
}) {
  return (
    <button
      type="button"
      className="v3-terminal-button"
      aria-label={label}
      title={label}
      onClick={onClick}
      disabled={disabled}
    >
      <Icon size={14} />
    </button>
  );
}
