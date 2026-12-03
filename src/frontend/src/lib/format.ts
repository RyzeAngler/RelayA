import type { FileAvailability, TaskStatus } from "../types/api";

export const taskLabels: Record<TaskStatus, string> = {
  queued: "发送中",
  pending_acceptance: "待接受",
  accepted: "待执行",
  starting: "启动中",
  running: "执行中",
  completed: "已完成",
  rejected: "已拒绝",
  failed: "失败",
  cancelled: "已取消",
};

export type Tone = "neutral" | "violet" | "green" | "amber" | "red";

export function getTaskTone(status: TaskStatus): Tone {
  if (status === "completed") return "green";
  if (status === "failed") return "red";
  if (status === "pending_acceptance" || status === "queued") return "amber";
  if (["accepted", "starting", "running"].includes(status)) return "violet";
  return "neutral";
}

export function isTaskTerminal(status: TaskStatus): boolean {
  return ["completed", "rejected", "failed", "cancelled"].includes(status);
}

export function formatDate(iso?: string | null): string {
  if (!iso || !Number.isFinite(Date.parse(iso))) return "—";
  return new Intl.DateTimeFormat("zh-CN", {
    dateStyle: "medium",
    timeStyle: "short",
  }).format(new Date(iso));
}

export function formatRelativeTime(iso?: string | null): string {
  if (!iso || !Number.isFinite(Date.parse(iso))) return "—";
  const minutes = Math.max(
    0,
    Math.floor((Date.now() - Date.parse(iso)) / 60000),
  );
  if (minutes < 1) return "刚刚";
  if (minutes < 60) return `${minutes} 分钟前`;
  if (minutes < 1440) return `${Math.floor(minutes / 60)} 小时前`;
  return formatDate(iso);
}

export function formatFileSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1048576) return `${Math.round(bytes / 1024)} KB`;
  return `${(bytes / 1048576).toFixed(1)} MB`;
}

export function formatShortId(id: string): string {
  return id.length > 18 ? `${id.slice(0, 9)}…${id.slice(-5)}` : id;
}

const fileAvailabilityLabels: Record<FileAvailability, string> = {
  ready: "可下载",
  receiving: "传输中",
  failed: "传输失败",
  missing: "文件缺失",
};

export function formatFileAvailability(
  value: FileAvailability | string,
): string {
  return (fileAvailabilityLabels as Record<string, string>)[value] ?? value;
}

export async function copyText(value: string): Promise<void> {
  if (!navigator.clipboard) throw new Error("当前环境无法访问剪贴板");
  await navigator.clipboard.writeText(value);
}

export function formatDurationSeconds(seconds: number): string {
  const safe = Math.max(0, Math.floor(seconds));
  if (safe < 60) return `${safe} 秒`;
  const minutes = Math.floor(safe / 60);
  if (minutes < 60) return `${minutes} 分钟`;
  const hours = Math.floor(minutes / 60);
  const remMinutes = minutes % 60;
  if (hours < 24)
    return remMinutes ? `${hours} 小时 ${remMinutes} 分钟` : `${hours} 小时`;
  const days = Math.floor(hours / 24);
  const remHours = hours % 24;
  return remHours ? `${days} 天 ${remHours} 小时` : `${days} 天`;
}
