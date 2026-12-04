import { requestStudio } from "./studioApi";
import type { StudioRoom } from "../types/studio";

export interface MemoryEntry {
  timestamp: string;
  agent: string;
  content: string;
}
export const fileSession = (id: string) =>
  /^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/.test(id);
export const memoryKey = (room: StudioRoom) =>
  ["studio", "memory", room.id, room.active_session_id] as const;
const memoryPath = (room: StudioRoom) =>
  `/rooms/${encodeURIComponent(room.id)}/sessions/${encodeURIComponent(room.active_session_id)}/memory`;
export const studioMemory = {
  list: (room: StudioRoom, signal?: AbortSignal) =>
    requestStudio<{ entries: MemoryEntry[] }>(memoryPath(room), { signal }),
  append: (
    room: StudioRoom,
    req: { request_id: string; content: string; source_message_id?: string },
  ) =>
    requestStudio<MemoryEntry>(memoryPath(room), { method: "POST", body: req }),
};
