import { useId } from "react";
import "./agent-icon.css";

const palette = {
  codex: { color: "#3b82f6", glow: "rgba(59,130,246,0.32)" },
  antigravity: { color: "#a855f7", glow: "rgba(168,85,247,0.32)" },
  claude: { color: "#f59e0b", glow: "rgba(245,158,11,0.32)" },
  generic: { color: "#10b981", glow: "rgba(16,185,129,0.32)" },
} as const;

function brandOf(type?: string) {
  switch (type) {
    case "codex":
    case "antigravity":
    case "claude":
      return type;
    default:
      return "generic";
  }
}

export function agentPalette(type: string) {
  return palette[brandOf(type)];
}

export function AgentIcon({
  type,
  size = 20,
}: {
  type?: string;
  size?: number;
}) {
  const gradient = useId();
  const brand = brandOf(type);
  let shape;
  switch (brand) {
    case "codex":
      shape = (
        <>
          <rect
            x="3"
            y="5"
            width="18"
            height="14"
            rx="4"
            stroke="#60a5fa"
            strokeWidth="1.8"
            fill="rgba(59,130,246,0.16)"
          />
          <circle cx="9" cy="11.5" r="1.4" fill="#93c5fd" />
          <circle cx="15" cy="11.5" r="1.4" fill="#93c5fd" />
          <path
            d="M9.5 15.2h5"
            stroke="#60a5fa"
            strokeWidth="1.6"
            strokeLinecap="round"
          />
          <path
            d="M12 2.5v2.5"
            stroke="#60a5fa"
            strokeWidth="1.8"
            strokeLinecap="round"
          />
        </>
      );
      break;
    case "antigravity": {
      const stroke = `url(#${gradient})`;
      shape = (
        <>
          <defs>
            <linearGradient id={gradient} x1="0%" y1="100%" x2="100%" y2="0%">
              <stop offset="0%" stopColor="#38bdf8" />
              <stop offset="50%" stopColor="#a855f7" />
              <stop offset="100%" stopColor="#f43f5e" />
            </linearGradient>
          </defs>
          <path
            d="M12 3.5L4.5 20h3.6l1.7-4h4.4l1.7 4h3.6L12 3.5z"
            stroke={stroke}
            strokeWidth="1.9"
            strokeLinejoin="round"
            fill="rgba(168,85,247,0.14)"
          />
          <path
            d="M10.2 13.2L12 8.8l1.8 4.4"
            stroke={stroke}
            strokeWidth="1.7"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        </>
      );
      break;
    }
    case "claude":
      shape = (
        <>
          <path
            d="M12 3v18M3 12h18M5.6 5.6l12.8 12.8M18.4 5.6L5.6 18.4"
            stroke="#f59e0b"
            strokeWidth="2"
            strokeLinecap="round"
          />
          <circle cx="12" cy="12" r="3" fill="#fbbf24" />
        </>
      );
      break;
    default:
      shape = (
        <>
          <path
            d="M4 13c2.5-5 6.5-7 10.5-6 3 .8 5 3.3 5.5 6.2-2.2 3.2-6 4.8-10 4.3-2.8-.3-4.8-2-6-4.5z"
            stroke="#10b981"
            strokeWidth="1.8"
            fill="rgba(16,185,129,0.16)"
          />
          <circle cx="15" cy="11.2" r="1.3" fill="#34d399" />
        </>
      );
  }
  return (
    <svg
      className="studio-agent-icon"
      data-brand={brand}
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      aria-hidden="true"
      style={{ width: size, height: size }}
    >
      {shape}
    </svg>
  );
}
