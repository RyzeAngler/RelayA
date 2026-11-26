import type { ApiEnvelope, EventMessage } from "../types/api";
import { API_BASE, applyAuthorization } from "./httpClient";

const RECONNECT_DELAY_MS = 1500;

interface ParsedSseBlock {
  eventId?: string;
  data: string;
}

function parseSseBlock(block: string): ParsedSseBlock {
  const fields = new Map<string, string>();
  const dataLines: string[] = [];
  block.split("\n").forEach((line) => {
    if (line.startsWith(":")) return;
    const colon = line.indexOf(":");
    if (colon < 0) return;
    const name = line.slice(0, colon);
    const value = line.slice(colon + 1).replace(/^ /, "");
    if (name === "data") dataLines.push(value);
    else fields.set(name, value);
  });
  return {
    eventId: fields.get("id"),
    data: dataLines.join("\n"),
  };
}

export function subscribeEventStream(
  onEvent: (event: EventMessage) => void,
  onError?: () => void,
  onConnect?: () => void,
): () => void {
  const controller = new AbortController();
  let lastEventId = "";

  const connect = async () => {
    while (!controller.signal.aborted) {
      try {
        const headers = new Headers({ Accept: "text/event-stream" });
        if (lastEventId) headers.set("Last-Event-ID", lastEventId);
        applyAuthorization(headers);
        const response = await fetch(
          `${API_BASE}/events/stream?types=task.*,peer.*,agent.*,settings.*`,
          { headers, signal: controller.signal },
        );
        if (response.status === 410) lastEventId = "";
        if (!response.ok || !response.body) {
          throw new Error(`event stream returned HTTP ${response.status}`);
        }
        onConnect?.();
        const reader = response.body.getReader();
        const decoder = new TextDecoder();
        let buffer = "";
        while (!controller.signal.aborted) {
          const { value, done } = await reader.read();
          if (done) {
            onError?.();
            break;
          }
          buffer = (
            buffer + decoder.decode(value, { stream: true })
          ).replaceAll("\r\n", "\n");
          let boundary = buffer.indexOf("\n\n");
          while (boundary >= 0) {
            const parsed = parseSseBlock(buffer.slice(0, boundary));
            buffer = buffer.slice(boundary + 2);
            if (parsed.eventId !== undefined) lastEventId = parsed.eventId;
            if (parsed.data) {
              const envelope = JSON.parse(
                parsed.data,
              ) as ApiEnvelope<EventMessage>;
              if (envelope.code === 0) onEvent(envelope.data);
            }
            boundary = buffer.indexOf("\n\n");
          }
        }
      } catch {
        if (!controller.signal.aborted) onError?.();
      }
      if (!controller.signal.aborted) {
        await new Promise((resolve) =>
          window.setTimeout(resolve, RECONNECT_DELAY_MS),
        );
      }
    }
  };

  void connect();
  return () => controller.abort();
}
