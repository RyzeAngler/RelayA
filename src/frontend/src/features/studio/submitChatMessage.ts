import { studioApi } from "../../api/studioApi";
import type { MessageInput } from "../../types/studio";

// A failed POST may already be committed. Retain its identity across room changes
// and the new-session → composer handoff, until the server acknowledges receipt.
const unconfirmed = new Map<string, string>();

export async function submitChatMessage(roomID: string, input: MessageInput) {
  const signature = JSON.stringify([
    roomID,
    input.content_markdown,
    input.mention_all,
    [...input.agent_ids].sort(),
    input.no_file_edit_requested,
  ]);
  const id = unconfirmed.get(signature) ?? crypto.randomUUID();
  unconfirmed.set(signature, id);
  const message = await studioApi.sendMessage(roomID, {
    ...input,
    client_submission_id: id,
  });
  if (unconfirmed.get(signature) === id) unconfirmed.delete(signature);
  return message;
}
