import { create } from "zustand";
interface StudioWorkspace {
  projectID: string;
  roomID: string;
  focusNewRoomID: string;
  roomCreation: { projectID?: string } | null;
  mode: "chat" | "terminal";
  configOpen: boolean;
  drafts: Record<string, string>;
  selectProject: (id: string) => void;
  selectRoom: (id: string, focusComposer?: boolean) => void;
  startRoom: (projectID?: string) => void;
  setMode: (mode: StudioWorkspace["mode"]) => void;
  setConfigOpen: (open: boolean) => void;
  setDraft: (sessionID: string, value: string) => void;
}
export const useStudioWorkspace = create<StudioWorkspace>((set) => ({
  projectID: "",
  roomID: "",
  focusNewRoomID: "",
  roomCreation: null,
  mode: "terminal",
  configOpen: false,
  drafts: {},
  selectProject: (projectID) =>
    set({
      projectID,
      roomID: "",
      roomCreation: null,
      configOpen: false,
    }),
  selectRoom: (roomID, focusComposer = false) =>
    set({
      roomID,
      focusNewRoomID: focusComposer ? roomID : "",
      roomCreation: null,
      configOpen: false,
    }),
  startRoom: (projectID) =>
    set({ roomCreation: { projectID }, configOpen: false }),
  setMode: (mode) => set({ mode }),
  setConfigOpen: (configOpen) => set({ configOpen }),
  setDraft: (sessionID, value) =>
    set((state) => ({ drafts: { ...state.drafts, [sessionID]: value } })),
}));
