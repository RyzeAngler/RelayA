import type { ReactNode } from "react";
import { Check } from "lucide-react";
import { getTaskTone, taskLabels, type Tone } from "../lib/format";
import type { TaskStatus } from "../types/api";

export function Badge({
  tone = "neutral",
  children,
  pulse = false,
  icon,
}: {
  tone?: Tone;
  children: ReactNode;
  pulse?: boolean;
  icon?: ReactNode;
}) {
  return (
    <span className={`badge badge-${tone} ${pulse ? "is-live" : ""}`}>
      {icon ?? <span className="status-dot" aria-hidden="true" />}
      {children}
    </span>
  );
}

export function TaskBadge({
  status,
  cancelling,
}: {
  status: TaskStatus;
  cancelling?: boolean;
}) {
  return (
    <Badge
      tone={cancelling ? "amber" : getTaskTone(status)}
      pulse={status === "running" && !cancelling}
      icon={status === "completed" ? <Check size={13} /> : undefined}
    >
      {cancelling ? "取消中" : taskLabels[status]}
    </Badge>
  );
}
