import { useEffect } from "react";
import { useQueryClient } from "@tanstack/react-query";
import {
  connectionFromState,
  fetchConnection,
  getServiceConnection,
  subscribeServices,
} from "./serviceClients";
import { readSseFrames, waitForSseRetry } from "./sseClient";
import { getDesktopBridge } from "../lib/desktopBridge";
import type { RoomMessages } from "./roomMessageSnapshots";
import type { StudioEvent } from "../types/studio";

const RECONNECT_KEYS: readonly (readonly string[])[] = [
  ["studio", "projects"],
  ["studio", "rooms"],
  ["studio", "room"],
  ["studio", "messages"],
  ["studio", "consensus"],
  ["studio", "services"],
  ["studio", "usage"],
];

export function studioInvalidationKeys(
  event: StudioEvent,
): readonly (readonly string[])[] {
  switch (event.type) {
    case "stream.event":
    case "message.created":
    case "conflict.detected":
      return [
        event.room_id
          ? ["studio", "messages", event.room_id]
          : ["studio", "messages"],
      ];
    case "message.updated":
      return [
        event.room_id
          ? ["studio", "messages", event.room_id]
          : ["studio", "messages"],
        ["studio", "usage"],
      ];
    case "turn.queued":
      return [
        event.room_id ? ["studio", "room", event.room_id] : ["studio", "room"],
        event.room_id
          ? ["studio", "messages", event.room_id]
          : ["studio", "messages"],
      ];
    case "agent.updated":
      return [
        event.room_id ? ["studio", "room", event.room_id] : ["studio", "room"],
        ["studio", "usage"],
      ];
    case "background_service.updated":
      return [["studio", "services"]];
    case "project.updated":
      return [["studio", "projects"]];
    case "room.updated":
      return [
        event.project_id
          ? ["studio", "rooms", event.project_id]
          : ["studio", "rooms"],
        event.room_id ? ["studio", "room", event.room_id] : ["studio", "room"],
      ];
    case "consensus.updated":
      return [
        event.project_id
          ? ["studio", "consensus", event.project_id]
          : ["studio", "consensus"],
      ];
    case "telemetry.error":
      return [["studio", "usage"]];
    case "stream_reset":
    default:
      return RECONNECT_KEYS;
  }
}

export function subscribeStudioEvents(
  onEvent: (event: StudioEvent) => void,
  onConnection: (live: boolean) => void,
): () => void {
  let controller: AbortController | undefined;
  let key = "";
  const unsubscribe = subscribeServices((state) => {
    const service = state.studio;
    const nextKey = `${service.status}:${service.baseUrl}:${service.apiToken}`;
    if (key === nextKey) return;
    key = nextKey;
    controller?.abort();
    onConnection(false);
    if (service.status !== "ready") return;
    const next = new AbortController();
    controller = next;
    const connection = getDesktopBridge()?.services
      ? Promise.resolve().then(() => connectionFromState("studio", service))
      : getServiceConnection("studio");
    void connection
      .then(async (endpoint) => {
        while (!next.signal.aborted) {
          try {
            const response = await fetchConnection(endpoint, "/events", {
              headers: { Accept: "text/event-stream" },
              signal: next.signal,
            });
            if (!response.ok || !response.body)
              throw new Error(`Studio events HTTP ${response.status}`);
            if (next.signal.aborted) {
              await response.body.cancel();
              break;
            }
            onConnection(true);
            await readSseFrames(
              response.body,
              next.signal,
              (block) => {
                if (block.data) onEvent(JSON.parse(block.data) as StudioEvent);
              },
              "Studio stream",
            );
          } catch (error) {
            if (!next.signal.aborted) {
              onConnection(false);
              console.debug("Studio stream reconnecting", error);
            }
          }
          if (!next.signal.aborted) {
            onConnection(false);
            await waitForSseRetry(next.signal);
          }
        }
      })
      .catch((error: unknown) => {
        if (!next.signal.aborted) {
          onConnection(false);
          console.error("Studio stream connection failed", error);
        }
      });
  });
  return () => {
    unsubscribe();
    controller?.abort();
  };
}

export function useStudioEventSync(): void {
  const client = useQueryClient();
  useEffect(() => {
    let timer: ReturnType<typeof setTimeout> | undefined;
    const pending = new Map<string, readonly string[]>();
    const flush = () => {
      timer = undefined;
      const keys = [...pending.values()];
      pending.clear();
      for (const queryKey of keys) void client.invalidateQueries({ queryKey });
    };
    const queue = (keys: readonly (readonly string[])[]) => {
      for (const queryKey of keys) pending.set(queryKey.join("\0"), queryKey);
      timer ??= setTimeout(flush, 150);
    };
    const stop = subscribeStudioEvents(
      (event) => {
        const snapshot = event.message;
        const keys = studioInvalidationKeys(event);
        if (!snapshot || snapshot.room_id !== event.room_id) {
          queue(keys);
          return;
        }
        const key = ["studio", "messages", snapshot.room_id];
        if (!client.getQueryData(key)) {
          queue(keys);
          return;
        }
        // The same merge policy handles live snapshots and in-flight REST reads.
        client.setQueryData<RoomMessages>(key, { messages: [snapshot] });
        queue(keys.filter((k) => k[1] !== "messages"));
      },
      (connected) => {
        if (connected) queue(RECONNECT_KEYS);
      },
    );
    return () => {
      stop();
      clearTimeout(timer);
      pending.clear();
    };
  }, [client]);
}
