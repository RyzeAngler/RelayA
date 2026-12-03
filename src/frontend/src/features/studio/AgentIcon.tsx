import { Bot, Cpu, SquareTerminal } from "lucide-react";
import "./agent-icon.css";

const agentIcons = new Map<string, typeof Bot>([
  ["codex", Bot],
  ["deepseek-harness", SquareTerminal],
]);
export function AgentIcon({ type }: { type?: string }) {
  if (type === "antigravity")
    return (
      <span className="plan-agent-icon antigravity">
        <img alt="" src="/antigravity.png" />
      </span>
    );
  const Glyph = agentIcons.get(type ?? "") ?? Cpu;
  return (
    <span
      aria-hidden="true"
      className={`plan-agent-icon ${type === "codex" ? "codex" : ""}`}
    >
      <Glyph size={19} strokeWidth={1.65} />
    </span>
  );
}
