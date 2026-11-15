import type { TaskStatus } from "../types/api";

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
export function taskTone(status: TaskStatus): Tone {
  if (status === "completed") return "green";
  if (status === "failed") return "red";
  if (status === "pending_acceptance" || status === "queued") return "amber";
  if (["accepted", "starting", "running"].includes(status)) return "violet";
  return "neutral";
}
export function isTerminal(status: TaskStatus) {
  return ["completed", "rejected", "failed", "cancelled"].includes(status);
}
export function formatDate(iso?: string | null) {
  if (!iso || !Number.isFinite(Date.parse(iso))) return "—";
  return new Intl.DateTimeFormat("zh-CN", {
    dateStyle: "medium",
    timeStyle: "short",
  }).format(new Date(iso));
}
export function relativeTime(iso?: string | null) {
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
export function fileSize(bytes: number) {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1048576) return `${Math.round(bytes / 1024)} KB`;
  return `${(bytes / 1048576).toFixed(1)} MB`;
}
export function shortId(id: string) {
  return id.length > 18 ? `${id.slice(0, 9)}…${id.slice(-5)}` : id;
}
export function fileAvailability(value: string) {
  return (
    (
      {
        ready: "可下载",
        transferring: "传输中",
        missing: "文件缺失",
        corrupted: "校验失败",
      } as Record<string, string>
    )[value] ?? value
  );
}
export async function copyText(value: string) {
  if (!navigator.clipboard) throw new Error("当前环境无法访问剪贴板");
  await navigator.clipboard.writeText(value);
}
