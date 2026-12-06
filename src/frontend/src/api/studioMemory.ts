import { requestStudio } from "./studioApi";
import type { StudioRoom } from "../types/studio";

export interface MemoryEntry {
  id: string;
  version: number;
  timestamp: string;
  agent: string;
  content: string;
}
export interface MemoryChange {
  request_id: string;
  expected_version: number;
}
interface MemoryReceipt {
  id: string;
  version: number;
  digest: string;
  status: "edited" | "deleted";
}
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
  edit: (
    room: StudioRoom,
    id: string,
    req: MemoryChange & { content: string },
  ) =>
    requestStudio<MemoryReceipt>(
      `${memoryPath(room)}/${encodeURIComponent(id)}`,
      { method: "PATCH", body: req },
    ),
  remove: (room: StudioRoom, id: string, req: MemoryChange) =>
    requestStudio<MemoryReceipt>(
      `${memoryPath(room)}/${encodeURIComponent(id)}`,
      { method: "DELETE", body: req },
    ),
};
