import {
  queryOptions,
  skipToken,
  useMutation,
  useQueryClient,
} from "@tanstack/react-query";
import { mergeRoomMessages, type RoomMessages } from "./roomMessageSnapshots";
import { studioPlans } from "./studioPlans";
import { studioApi } from "./studioApi";
import type { StudioAgentType } from "../types/studio";

export const studioQueries = {
  planning: (sessionID: string, submissionID: string) =>
    queryOptions<string>({
      queryKey: ["studio", "planning", sessionID, submissionID],
      queryFn: skipToken,
      gcTime: 30_000,
    }),
  models: (provider: StudioAgentType) =>
    queryOptions({
      queryKey: ["studio", "models", provider],
      queryFn: ({ signal }) => studioApi.models(provider, signal),
      staleTime: 60_000,
    }),
  health: () =>
    queryOptions({
      queryKey: ["studio", "health"],
      queryFn: ({ signal }) => studioApi.health(signal),
      refetchInterval: 15000,
    }),
  catalog: () =>
    queryOptions({
      queryKey: ["studio", "catalog"],
      queryFn: ({ signal }) => studioApi.catalog(signal),
      staleTime: 30000,
    }),
  projects: () =>
    queryOptions({
      queryKey: ["studio", "projects"],
      queryFn: ({ signal }) => studioApi.projects(signal),
    }),
  rooms: (projectID: string) =>
    queryOptions({
      queryKey: ["studio", "rooms", projectID],
      queryFn: ({ signal }) => studioApi.rooms(projectID, signal),
      enabled: Boolean(projectID),
    }),
  room: (roomID: string) =>
    queryOptions({
      queryKey: ["studio", "room", roomID],
      queryFn: ({ signal }) => studioApi.room(roomID, signal),
      enabled: Boolean(roomID),
      refetchInterval: 3000,
    }),
  plans: (roomID: string, sessionID: string) =>
    queryOptions({
      queryKey: ["studio", "plans", roomID, sessionID],
      queryFn: ({ signal }) => studioPlans.list(roomID, signal),
      enabled: Boolean(roomID && sessionID),
    }),
  messages: (roomID: string, sessionID: string) =>
    queryOptions({
      queryKey: ["studio", "messages", roomID, sessionID],
      queryFn: ({ signal }) => studioApi.messages(roomID, signal),
      structuralSharing: (previous, incoming) =>
        mergeRoomMessages(
          previous as RoomMessages | undefined,
          incoming as RoomMessages,
        ),
      enabled: Boolean(roomID),
      refetchInterval: 3000,
    }),
  consensus: (projectID: string) =>
    queryOptions({
      queryKey: ["studio", "consensus", projectID],
      queryFn: ({ signal }) => studioApi.consensus(projectID, signal),
      enabled: Boolean(projectID),
    }),
  gitDiff: (roomID: string, enabled: boolean) =>
    queryOptions({
      queryKey: ["studio", "git-diff", roomID],
      queryFn: ({ signal }) => studioApi.gitDiff(roomID, signal),
      enabled: Boolean(roomID) && enabled,
    }),
  services: () =>
    queryOptions({
      queryKey: ["studio", "services"],
      queryFn: ({ signal }) => studioApi.services(signal),
      refetchInterval: 5000,
    }),
  discovered: () =>
    queryOptions({
      queryKey: ["studio", "discovered"],
      queryFn: ({ signal }) => studioApi.discoverProcesses(signal),
      staleTime: 5000,
    }),
};

export function useStudioMutation<T, V>(
  mutationFn: (value: V) => Promise<T>,
  onSuccess?: (value: T) => void,
) {
  const client = useQueryClient();
  return useMutation({
    mutationFn,
    onSuccess: (value) => {
      void client.invalidateQueries({ queryKey: ["studio"] });
      onSuccess?.(value);
    },
  });
}
