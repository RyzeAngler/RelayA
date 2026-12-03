import { useRef } from "react";
import { studioApi } from "../../api/studioApi";
import { formatErrorMessage } from "../../api/queries";
import { useStudioMutation } from "../../api/studioQueries";
import { Button } from "../../components/ui";
import { useStudioWorkspace } from "../../state/studioWorkspace";
import type { RoomAgent } from "../../types/studio";
import { chatDraft } from "./composerModel";
import { submitChatMessage } from "./submitChatMessage";

import { AddressedTextarea } from "./AddressedTextarea";

export function RoomComposer({
  roomID,
  agents,
}: {
  roomID: string;
  agents: RoomAgent[];
}) {
  const draft = useStudioWorkspace((s) => s.drafts[roomID] ?? "");
  const setDraft = useStudioWorkspace((s) => s.setDraft);
  const submitting = useRef(false);
  const recipients = chatDraft(draft, agents);
  const names = recipients.mention_all
    ? "全部智能体"
    : agents
        .filter((a) => recipients.agent_ids.includes(a.id))
        .map((a) => a.display_name)
        .join("、");
  const active = agents.some(
    (a) => a.turn_status === "running" || a.turn_status === "stopping",
  );
  const stop = useStudioMutation(() => studioApi.cancelRoom(roomID));
  const send = useStudioMutation(submit);
  async function submit() {
    await submitChatMessage(roomID, recipients);
    if (useStudioWorkspace.getState().drafts[roomID] === draft)
      setDraft(roomID, "");
  }
  const canSend = Boolean(
    agents.length &&
      names &&
      recipients.content_markdown.trim() &&
      !send.isPending,
  );
  function sendDraft() {
    if (!canSend || submitting.current) return;
    submitting.current = true;
    send.mutate(undefined, {
      onSettled: () => {
        submitting.current = false;
      },
    });
  }
  return (
    <form
      className="room-composer surface"
      onSubmit={(event) => {
        event.preventDefault();
        sendDraft();
      }}
    >
      <AddressedTextarea
        key={roomID}
        label="协作消息"
        value={draft}
        rows={2}
        members={agents}
        disabled={!agents.length}
        readOnly={send.isPending}
        onChange={(value) => setDraft(roomID, value)}
        onSend={sendDraft}
        placeholder={
          agents.length
            ? "输入消息，开头 @ 选择接收人，Enter 发送，Shift+Enter 换行…"
            : "先添加协作智能体"
        }
      />
      <div className="composer-actions">
        {active && (
          <Button
            variant="ghost"
            busy={stop.isPending}
            title="停止本会话所有进行中及排队的任务"
            onClick={() => stop.mutate()}
          >
            停止全部任务
          </Button>
        )}
        <Button
          type="submit"
          variant="primary"
          busy={send.isPending}
          disabled={!canSend}
          aria-label={"发送协作消息" + (names ? "给" + names : "")}
        >
          发送
        </Button>
      </div>
      {send.isError && (
        <p role="alert" className="error-message">
          {formatErrorMessage(send.error)}
        </p>
      )}
      {stop.isError && (
        <p role="alert" className="error-message">
          {formatErrorMessage(stop.error)}
        </p>
      )}
    </form>
  );
}
