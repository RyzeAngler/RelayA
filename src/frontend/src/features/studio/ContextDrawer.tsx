import { useState, useEffect } from "react";
import type { RoomAgent } from "../../types/studio";
import { ConsensusPanel } from "./ConsensusPanel";
import { AgentContext } from "./AgentContext";

export type ContextDrawerTab = "consensus" | "context";

export function ContextDrawer({
  projectID,
  roomID,
  agents,
  selectedID,
  onSelect,
  tab,
  onTabChange,
}: {
  projectID: string;
  roomID: string;
  agents: RoomAgent[];
  selectedID: string;
  onSelect: (id: string) => void;
  tab?: ContextDrawerTab;
  onTabChange?: (tab: ContextDrawerTab) => void;
}) {
  const [internalTab, setInternalTab] = useState<ContextDrawerTab>("consensus");
  const activeTab = tab ?? internalTab;
  const setTab = (next: ContextDrawerTab) => {
    if (onTabChange) onTabChange(next);
    else setInternalTab(next);
  };
  const effectiveAgentID =
    agents.find((agent) => agent.id === selectedID)?.id ?? agents[0]?.id ?? "";
  useEffect(() => {
    if (tab === undefined && selectedID) setInternalTab("context");
  }, [selectedID, tab]);
  return (
    <aside className="context-panel surface" aria-label="项目共识与上下文">
      <div className="studio-segmented">
        <button
          type="button"
          aria-pressed={activeTab === "consensus"}
          className={activeTab === "consensus" ? "active" : ""}
          onClick={() => setTab("consensus")}
        >
          项目共识
        </button>
        <button
          type="button"
          aria-pressed={activeTab === "context"}
          className={activeTab === "context" ? "active" : ""}
          onClick={() => setTab("context")}
        >
          上下文明细
        </button>
      </div>
      {activeTab === "consensus" ? (
        <ConsensusPanel projectID={projectID} />
      ) : (
        <AgentContext
          key={effectiveAgentID}
          roomID={roomID}
          agents={agents}
          selectedID={selectedID}
          onSelect={onSelect}
        />
      )}
    </aside>
  );
}
