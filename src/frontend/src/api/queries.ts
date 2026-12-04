import { useEffect, useState } from "react";
import {
  MutationCache,
  QueryClient,
  queryOptions,
  useQueryClient,
} from "@tanstack/react-query";
import { toast } from "sonner";
import { desktopApi, DesktopApiError } from "./desktopApi";
import type { TaskSummary } from "../types/api";

export function formatErrorMessage(error: unknown): string {
  if (
    error instanceof DesktopApiError &&
    error.service === "hub" &&
    ((error.status === 412 && error.code === 10008) ||
      (error.status === 409 &&
        ["conflict", "revision conflict", "revision mismatch"].includes(
          error.message,
        )))
  )
    return "数据已更新，请刷新后重试";
  if (error instanceof DesktopApiError && error.status === 409) {
    switch (error.message) {
      case "AGENT_BUSY_IN_CHAT":
        return "智能体正在对话中执行，请等待完成或停止后再打开运行窗口";
      case "AGENT_ATTACHED_TO_TUI":
        return "运行窗口正在使用此会话。关闭运行窗口后可继续对话";
      case "AGENT_SESSION_UNBOUND":
        return "尚无可复用的会话。请先在对话中向该智能体发送消息";
    }
  }
  if (error instanceof TypeError) return "无法连接 Suxuan，请检查本机服务";
  return error instanceof Error ? error.message : "操作失败，请重试";
}

export const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 10_000,
      retry: (count, error) =>
        count < 1 && !(error instanceof DesktopApiError && error.status < 500),
    },
  },
  mutationCache: new MutationCache({
    onError: (error) => toast.error(formatErrorMessage(error)),
  }),
});

async function readMailbox(mailbox: "inbox" | "sent", signal: AbortSignal) {
  const items: TaskSummary[] = [];
  let page = 1;
  while (true) {
    const result = await desktopApi.listTasks(mailbox, page, 100, signal);
    items.push(...result.items);
    if (!result.pagination.has_next) break;
    page += 1;
  }
  return items;
}

export function mergeTasks(...mailboxes: TaskSummary[][]) {
  const tasks = new Map<string, TaskSummary>();
  mailboxes.flat().forEach((task) => {
    if (
      !tasks.has(task.task_id) ||
      tasks.get(task.task_id)!.revision < task.revision
    )
      tasks.set(task.task_id, task);
  });
  return [...tasks.values()].sort(
    (a, b) =>
      b.created_at.localeCompare(a.created_at) ||
      a.task_id.localeCompare(b.task_id),
  );
}

export const queries = {
  node: () =>
    queryOptions({
      queryKey: ["node"],
      queryFn: ({ signal }) => desktopApi.getLocalNode(signal),
      refetchInterval: 15_000,
    }),
  settings: () =>
    queryOptions({
      queryKey: ["settings"],
      queryFn: ({ signal }) => desktopApi.getSettings(signal),
    }),
  connection: () =>
    queryOptions({
      queryKey: ["connection"],
      queryFn: ({ signal }) => desktopApi.getConnection(signal),
      refetchInterval: 15_000,
    }),
  agents: () =>
    queryOptions({
      queryKey: ["agents"],
      queryFn: ({ signal }) => desktopApi.listAgents(signal),
      refetchInterval: 15_000,
    }),
  tasks: () =>
    queryOptions({
      queryKey: ["tasks"],
      queryFn: async ({ signal }) => {
        const [inbox, sent] = await Promise.all([
          readMailbox("inbox", signal),
          readMailbox("sent", signal),
        ]);
        return mergeTasks(inbox, sent);
      },
      refetchInterval: 30_000,
    }),
  task: (id: string) =>
    queryOptions({
      queryKey: ["task", id],
      queryFn: ({ signal }) => desktopApi.getTask(id, true, signal),
    }),
  team: (search: string, page: number) =>
    queryOptions({
      queryKey: ["team", search, page],
      queryFn: ({ signal }) =>
        desktopApi.listTeamMembers(
          { query: search, page, pageSize: 12 },
          signal,
        ),
    }),
  member: (id: string) =>
    queryOptions({
      queryKey: ["member", id],
      queryFn: ({ signal }) => desktopApi.getTeamMember(id, signal),
    }),
};

export function useEventSync() {
  const client = useQueryClient();
  const [isLiveSync, setIsLiveSync] = useState(false);
  useEffect(() => {
    const pending = new Set<string>();
    let timer: ReturnType<typeof setTimeout> | undefined;
    const flush = () => {
      pending.forEach((key) => {
        void client.invalidateQueries({ queryKey: [key] });
      });
      pending.clear();
      timer = undefined;
    };
    const enqueue = (...keys: string[]) => {
      keys.forEach((key) => pending.add(key));
      timer ??= setTimeout(flush, 150);
    };
    const stop = desktopApi.subscribe(
      (event) => {
        if (event.type.startsWith("task.")) enqueue("tasks", "task", "agents");
        if (event.type.startsWith("peer."))
          enqueue("connection", "team", "member", "node");
        if (event.type.startsWith("agent.")) enqueue("agents", "task");
        if (event.type.startsWith("settings."))
          enqueue("settings", "node", "agents");
      },
      () => setIsLiveSync(false),
      () => {
        setIsLiveSync(true);
        enqueue(
          "node",
          "tasks",
          "task",
          "settings",
          "agents",
          "connection",
          "team",
          "member",
        );
      },
    );
    return () => {
      stop();
      clearTimeout(timer);
    };
  }, [client]);
  return isLiveSync;
}
