import { studioRuns } from "../../api/studioRuns";
import type { StudioRoom } from "../../types/studio";
import { scanMentions } from "./composerModel";

import type { DeliveryMode, DeliverySpec } from "../../types/studioRuns";

const pendingSubmissionIDs = new Map<string, string>();

export async function submitRun(
  room: StudioRoom,
  encodedText: string,
  {
    temporaryHostID,
    deliveryMode,
    outputs,
  }: {
    temporaryHostID?: string;
    deliveryMode?: DeliveryMode;
    outputs?: DeliverySpec[];
  } = {},
) {
  const signature = JSON.stringify([
    room.id,
    room.active_session_id,
    room.host_agent_id,
    room.always_use_host,
    encodedText,
    deliveryMode,
    outputs,
  ]);
  const submissionID =
    pendingSubmissionIDs.get(signature) ?? crypto.randomUUID();
  pendingSubmissionIDs.set(signature, submissionID);
  const run = await studioRuns.create({
    room_id: room.id,
    session_id: room.active_session_id,
    content_markdown: encodedText,
    ...(deliveryMode && { delivery_mode: deliveryMode }),
    ...(outputs && { outputs }),
    ...(temporaryHostID && { temporary_host_agent_id: temporaryHostID }),
    mentions: scanMentions(encodedText),
    client_submission_id: submissionID,
  });
  if (pendingSubmissionIDs.get(signature) === submissionID)
    pendingSubmissionIDs.delete(signature);
  return run;
}
