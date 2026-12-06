import { useEffect } from "react";
import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import {
  connectionFromState,
  fetchConnection,
  getServiceConnection,
  subscribeServices,
} from "./serviceClients";
import { readSseFrames, waitForSseRetry } from "./sseClient";
import { applyTurn, runStatus, type RoomRuns } from "./runSnapshots";
import { studioQueries } from "./studioQueries";
import { getDesktopBridge } from "../lib/desktopBridge";
import type { RoomMessages } from "./roomMessageSnapshots";
import type { RoomDetail, StudioEvent } from "../types/studio";
import type { Run } from "../types/studioRuns";

const RECONNECT_KEYS: readonly (readonly string[])[] = [
  ["studio", "projects"],
  ["studio", "rooms"],
  ["studio", "room"],
  ["studio", "messages"],
  ["studio", "runs"],
  ["studio", "native-interactions"],
  ["studio", "memory"],
  ["studio", "consensus"],
  ["studio", "services"],
  ["studio", "usage"],
];

export function studioInvalidationKeys(
  event: StudioEvent,
): readonly (readonly string[])[] {
  const roomKeys = () => [
    event.project_id
      ? ["studio", "rooms", event.project_id]
      : ["studio", "rooms"],
    event.room_id ? ["studio", "room", event.room_id] : ["studio", "room"],
  ];
  switch (event.type) {
    case "run.created":
      return [
        ...roomKeys(),
        ["studio", "runs", ...(event.room_id ? [event.room_id] : [])],
        ["studio", "messages", ...(event.room_id ? [event.room_id] : [])],
      ];
    case "turn.updated":
      return [
        ["studio", "room", ...(event.room_id ? [event.room_id] : [])],
        ["studio", "runs", ...(event.room_id ? [event.room_id] : [])],
        ["studio", "messages", ...(event.room_id ? [event.room_id] : [])],
      ];
    case "message.created":
      if (event.message?.sender_kind === "user") {
        return [...roomKeys(), ["studio", "messages", event.message.room_id]];
      }
      return [
        event.room_id
          ? ["studio", "messages", event.room_id]
          : ["studio", "messages"],
      ];
    case "stream.event":
      if (event.room_id && event.stream_event?.type === "waiting_for_input")
        return [
          ["studio", "native-interactions", event.room_id],
          ["studio", "messages", event.room_id],
        ];
      return [
        event.room_id
          ? ["studio", "messages", event.room_id]
          : ["studio", "messages"],
      ];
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
    case "agent.updated":
      return [
        event.room_id ? ["studio", "room", event.room_id] : ["studio", "room"],
        ["studio", "usage"],
      ];
    case "background_service.updated":
      return [["studio", "services"]];
    case "project.updated":
      return [["studio", "projects"]];
    case "room.session.reset":
      if (!event.room_id) return RECONNECT_KEYS;
      return [
        ["studio", "rooms"],
        ["studio", "room", event.room_id],
        ["studio", "messages", event.room_id],
        ["studio", "runs", event.room_id],
      ];
    case "room.updated":
      return roomKeys();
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

async function notifyFinishedRun(
  client: QueryClient,
  event: StudioEvent,
  cached: Run | undefined,
  notified: Set<string>,
) {
  const { room_id: roomID, session_id: sessionID, turn } = event;
  const bridge = getDesktopBridge();
  if (!bridge || !turn || !roomID || notified.has(turn.run_id)) return;
  if (!["completed", "failed", "skipped", "cancelled"].includes(turn.status))
    return;
  let run = cached;
  // A run can finish in a room that has never been opened in this window.
  if (!run && sessionID) {
    const snapshot = await client.fetchQuery({
      ...studioQueries.runs(roomID, sessionID),
      staleTime: 0,
    });
    run = snapshot.runs.find(
      (item) => item.id === turn.run_id && item.session_id === sessionID,
    );
  }
  if (!run || run.turns.length < 2 || notified.has(run.id)) return;
  const status = runStatus(run);
  if (status !== "completed" && status !== "failed") return;
  const room = client.getQueryData<RoomDetail>(["studio", "room", roomID]);
  const title = room?.room.title.trim().slice(0, 160) || "协作会话";
  notified.add(run.id);
  try {
    await bridge.notify({ status, title });
  } catch (error) {
    notified.delete(run.id);
    throw error;
  }
}

export function useStudioEventSync(): void {
  const client = useQueryClient();
  useEffect(() => {
    let timer: ReturnType<typeof setTimeout> | undefined;
    const pending = new Map<string, readonly string[]>();
    const notified = new Set<string>();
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
        if (event.type === "run.created" || event.type === "turn.updated") {
          const keys = studioInvalidationKeys(event);
          let applied = false;
          if (
            event.type === "run.created" &&
            event.run &&
            event.run.room_id === event.room_id
          ) {
            const run = event.run;
            const key = studioQueries.runs(
              run.room_id,
              run.session_id,
            ).queryKey;
            if (client.getQueryData(key)) {
              client.setQueryData<RoomRuns>(key, (previous) => ({
                runs: [
                  ...(previous?.runs ?? []).filter((r) => r.id !== run.id),
                  run,
                ],
              }));
              applied = true;
            }
          } else if (
            event.type === "turn.updated" &&
            event.room_id &&
            event.turn
          ) {
            const turn = event.turn;
            let updatedRun: Run | undefined;
            for (const [key, snapshot] of client.getQueriesData<RoomRuns>({
              queryKey: ["studio", "runs", event.room_id],
            })) {
              if (snapshot?.runs.some((run) => run.id === turn.run_id)) {
                const updated = applyTurn(snapshot, turn);
                client.setQueryData(key, updated);
                updatedRun = updated.runs.find((run) => run.id === turn.run_id);
                applied = true;
              }
            }
            void notifyFinishedRun(client, event, updatedRun, notified).catch(
              (error: unknown) =>
                console.error("Studio notification failed", error),
            );
          }
          queue(applied ? keys.filter((key) => key[1] !== "runs") : keys);
          return;
        }
        const snapshot = event.message;
        const keys = studioInvalidationKeys(event);
        if (!snapshot || snapshot.room_id !== event.room_id) {
          queue(keys);
          return;
        }
        const room = client.getQueryData<RoomDetail>([
          "studio",
          "room",
          snapshot.room_id,
        ]);
        const key = [
          "studio",
          "messages",
          snapshot.room_id,
          room?.room.active_session_id,
        ];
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
