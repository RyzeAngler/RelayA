import type { StudioRoom } from "../types/studio";
import type { Run, RunInput } from "../types/studioRuns";
import { requestStudio } from "./studioApi";

const roomPath = (roomID: string) => `/rooms/${encodeURIComponent(roomID)}`;

export const studioRuns = {
  list: (roomID: string, signal?: AbortSignal) =>
    requestStudio<{ runs: Run[] }>(`${roomPath(roomID)}/runs`, { signal }),
  create: ({ room_id, ...input }: RunInput) =>
    requestStudio<Run>(`${roomPath(room_id)}/runs`, {
      method: "POST",
      body: input,
    }),
  artifact: (
    roomID: string,
    runID: string,
    turnID: string,
    path: string,
    signal?: AbortSignal,
  ) =>
    requestStudio<{ content: string }>(
      `${roomPath(roomID)}/runs/${encodeURIComponent(runID)}/turns/${encodeURIComponent(turnID)}/artifact?path=${encodeURIComponent(path)}`,
      { signal },
    ),
  settings: (
    roomID: string,
    settings: Partial<Pick<StudioRoom, "host_agent_id" | "always_use_host">>,
  ) =>
    requestStudio<StudioRoom>(`${roomPath(roomID)}/orchestration`, {
      method: "PATCH",
      body: settings,
    }),
};
