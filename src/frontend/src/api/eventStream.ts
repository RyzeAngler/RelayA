import type { ApiEnvelope, EventMessage } from "../types/api";
import { getDesktopBridge, type ServicesState } from "../lib/desktopBridge";
import {
  connectionFromState,
  fetchConnection,
  getServiceConnection,
  subscribeServices,
  type ServiceConnection,
} from "./serviceClients";
import { readSseFrames, waitForSseRetry } from "./sseClient";

export function subscribeEventStream(
  onEvent: (event: EventMessage) => void,
  onError?: () => void,
  onConnect?: () => void,
): () => void {
  let controller: AbortController | undefined;
  let connectionKey = "";
  const reconnect = (state: ServicesState) => {
    const hub = state.hub;
    const key = `${hub.status}:${hub.baseUrl}:${hub.apiToken}`;
    if (key === connectionKey) return;
    connectionKey = key;
    controller?.abort();
    if (hub.status !== "ready") {
      onError?.();
      return;
    }
    const next = new AbortController();
    controller = next;
    const connection = getDesktopBridge()?.services
      ? Promise.resolve().then(() => connectionFromState("hub", hub))
      : getServiceConnection("hub");
    void connection.then(
      (value) => runStream(value, next.signal, onEvent, onError, onConnect),
      () => {
        if (!next.signal.aborted) onError?.();
      },
    );
  };
  const unsubscribe = subscribeServices(reconnect);
  return () => {
    unsubscribe();
    controller?.abort();
  };
}

async function runStream(
  connection: ServiceConnection,
  signal: AbortSignal,
  onEvent: (event: EventMessage) => void,
  onError?: () => void,
  onConnect?: () => void,
) {
  let lastEventId = "";
  while (!signal.aborted) {
    try {
      const headers = new Headers({ Accept: "text/event-stream" });
      if (lastEventId) headers.set("Last-Event-ID", lastEventId);
      const response = await fetchConnection(
        connection,
        "/events/stream?types=task.*,peer.*,agent.*,settings.*",
        { headers, signal },
      );
      if (response.status === 410) lastEventId = "";
      if (!response.ok || !response.body) {
        throw new Error(`event stream returned HTTP ${response.status}`);
      }
      if (signal.aborted) {
        await response.body.cancel();
        return;
      }
      onConnect?.();
      await readSseFrames(
        response.body,
        signal,
        (block) => {
          if (block.eventId !== undefined) lastEventId = block.eventId;
          if (block.data) {
            const envelope = JSON.parse(
              block.data,
            ) as ApiEnvelope<EventMessage>;
            if (envelope.code === 0) onEvent(envelope.data);
          }
        },
        "Suxuan event stream",
      );
      if (!signal.aborted) onError?.();
    } catch {
      if (!signal.aborted) onError?.();
    }
    if (!signal.aborted) await waitForSseRetry(signal);
  }
}
