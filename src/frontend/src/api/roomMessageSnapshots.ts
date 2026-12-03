import { replaceEqualDeep } from "@tanstack/react-query";
import type { RoomMessage } from "../types/studio";

export type RoomMessages = { messages: RoomMessage[] };

// REST reads and SSE snapshots can arrive in either order. Within one seq,
// a running turn only appends text and steps. A final result gets a newer seq.
function isOlder(previous: RoomMessage, incoming: RoomMessage): boolean {
  if (previous.seq !== incoming.seq) return previous.seq > incoming.seq;
  return (
    (previous.status !== "queued" && incoming.status === "queued") ||
    previous.content_markdown.length > incoming.content_markdown.length ||
    (previous.trace_steps?.length ?? 0) > (incoming.trace_steps?.length ?? 0) ||
    Boolean(previous.conflict_alert && !incoming.conflict_alert)
  );
}

export function mergeRoomMessages(
  previous: RoomMessages | undefined,
  incoming: RoomMessages,
): RoomMessages {
  if (!previous) return incoming;
  const byID = new Map((previous.messages ?? []).map((row) => [row.id, row]));
  for (const row of incoming.messages ?? []) {
    const prior = byID.get(row.id);
    if (!prior || !isOlder(prior, row)) byID.set(row.id, row);
  }
  return replaceEqualDeep(previous, {
    messages: [...byID.values()].sort((a, b) => a.seq - b.seq),
  });
}
