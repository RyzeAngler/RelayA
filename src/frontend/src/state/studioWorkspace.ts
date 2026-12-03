import { create } from "zustand";
interface StudioWorkspace {
  projectID: string;
  roomID: string;
  focusNewRoomID: string;
  agentID: string;
  newProject: string | null;
  mode: "chat" | "terminal";
  dualTerminal: boolean;
  configOpen: boolean;
  drafts: Record<string, string>;
  unboundDrafts: Record<string, string>;
  setUnboundDraft: (sessionID: string, value: string) => void;
  selectProject: (id: string) => void;
  selectRoom: (id: string, focusComposer?: boolean) => void;
  selectAgent: (id: string) => void;
  startRoom: (projectID: string) => void;
  setMode: (mode: StudioWorkspace["mode"]) => void;
  setDualTerminal: (dual: boolean) => void;
  setConfigOpen: (open: boolean) => void;
  setDraft: (sessionID: string, value: string) => void;
}
export const useStudioWorkspace = create<StudioWorkspace>((set) => ({
  projectID: "",
  roomID: "",
  focusNewRoomID: "",
  agentID: "",
  newProject: null,
  mode: "chat",
  dualTerminal: false,
  configOpen: false,
  drafts: {},
  unboundDrafts: {},
  setUnboundDraft: (sessionID, value) =>
    set((state) => ({
      unboundDrafts: { ...state.unboundDrafts, [sessionID]: value },
    })),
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
  selectRoom: (roomID, focusComposer = false) =>
    set({
      roomID,
      focusNewRoomID: focusComposer ? roomID : "",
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
  setDraft: (sessionID, value) =>
    set((state) => ({ drafts: { ...state.drafts, [sessionID]: value } })),
}));
