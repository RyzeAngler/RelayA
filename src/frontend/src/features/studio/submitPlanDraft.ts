import { studioPlans } from "../../api/studioPlans";
import type { StudioRoom } from "../../types/studio";
import { scanMentions } from "./composerModel";

import type { DeliveryMode, DeliverySpec } from "../../types/studioPlans";

const pendingSubmissionIDs = new Map<string, string>();

export async function submitPlanDraft(
  room: StudioRoom,
  encodedText: string,
  {
    temporaryHostID,
    onSubmitting,
    deliveryMode,
    outputs,
  }: {
    temporaryHostID?: string;
    deliveryMode?: DeliveryMode;
    outputs?: DeliverySpec[];
    onSubmitting?: (submissionID: string) => void;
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
  onSubmitting?.(submissionID);
  const plan = await studioPlans.draft({
    room_id: room.id,
    session_id: room.active_session_id,
    encoded_text: encodedText,
    ...(deliveryMode && { delivery_mode: deliveryMode }),
    ...(outputs && { outputs }),
    ...(temporaryHostID && { temporary_host_agent_id: temporaryHostID }),
    mentions: scanMentions(encodedText),
    always_use_host: room.always_use_host,
    client_submission_id: submissionID,
  });
  if (pendingSubmissionIDs.get(signature) === submissionID)
    pendingSubmissionIDs.delete(signature);
  return plan;
}
