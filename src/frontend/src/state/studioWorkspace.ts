import { create } from "zustand";
interface StudioWorkspace {
  projectID: string;
  roomID: string;
  agentID: string;
  newProject: string | null;
  mode: "chat" | "terminal";
  dualTerminal: boolean;
  configOpen: boolean;
  drafts: Record<string, string>;
  selectProject: (id: string) => void;
  selectRoom: (id: string) => void;
  selectAgent: (id: string) => void;
  startRoom: (projectID: string) => void;
  setMode: (mode: StudioWorkspace["mode"]) => void;
  setDualTerminal: (dual: boolean) => void;
  setConfigOpen: (open: boolean) => void;
  setDraft: (roomID: string, value: string) => void;
}
export const useStudioWorkspace = create<StudioWorkspace>((set) => ({
  projectID: "",
  roomID: "",
  agentID: "",
  newProject: null,
  mode: "chat",
  dualTerminal: false,
  configOpen: false,
  drafts: {},
  selectProject: (projectID) =>
    set({
      projectID,
      roomID: "",
      agentID: "",
      newProject: null,
      mode: "chat",
      dualTerminal: false,
      configOpen: false,
    }),
  selectRoom: (roomID) =>
    set({
      roomID,
      agentID: "",
      newProject: null,
      mode: "chat",
      dualTerminal: false,
      configOpen: false,
    }),
  selectAgent: (agentID) => set({ agentID }),
  startRoom: (newProject) =>
    set({ newProject, mode: "chat", configOpen: false }),
  setMode: (mode) => set({ mode }),
  setDualTerminal: (dualTerminal) => set({ dualTerminal }),
  setConfigOpen: (configOpen) => set({ configOpen }),
  setDraft: (roomID, value) =>
    set((state) => ({ drafts: { ...state.drafts, [roomID]: value } })),
}));
