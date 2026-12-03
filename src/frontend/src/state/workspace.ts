import { create } from "zustand";

export type Page =
  | "studio"
  | "monitor"
  | "tasks"
  | "team"
  | "network"
  | "agents"
  | "hub-agents"
  | "settings";
export type Scope = "all" | "inbox" | "sent";
export type TaskFilter = "all" | "pending" | "ready" | "active" | "closed";
export type TaskSort = "created" | "updated";
export type NetworkCenter = { kind: "task" | "person"; id: string };
export type ExecutionDraft = { directory: string; agentId: string };

interface Workspace {
  page: Page;
  expandedTask: string | null;
  revealTask: string | null;
  scope: Scope;
  filter: TaskFilter;
  sort: TaskSort;
  search: string;
  taskPage: number;
  drafts: Record<string, ExecutionDraft>;
  settingsDirty: boolean;
  navigate: (page: Page) => void;
  openTask: (id: string) => void;
  setTaskView: (
    view: Partial<
      Pick<
        Workspace,
        | "scope"
        | "filter"
        | "sort"
        | "search"
        | "taskPage"
        | "expandedTask"
        | "revealTask"
      >
    >,
  ) => void;
  setDraft: (id: string, draft: Partial<ExecutionDraft>) => void;
  setSettingsDirty: (dirty: boolean) => void;
}

export const useWorkspace = create<Workspace>((set) => ({
  page: "studio",
  expandedTask: null,
  revealTask: null,
  scope: "all",
  filter: "all",
  sort: "created",
  search: "",
  taskPage: 1,
  drafts: {},
  settingsDirty: false,
  navigate: (page) => set({ page }),
  openTask: (id) =>
    set({
      page: "tasks",
      expandedTask: id,
      revealTask: id,
      scope: "all",
      filter: "all",
      search: "",
      taskPage: 1,
    }),
  setTaskView: (view) => set(view),
  setDraft: (id, draft) =>
    set((state) => ({
      drafts: {
        ...state.drafts,
        [id]: {
          ...(state.drafts[id] ?? { directory: "", agentId: "" }),
          ...draft,
        },
      },
    })),
  setSettingsDirty: (settingsDirty) => set({ settingsDirty }),
}));
