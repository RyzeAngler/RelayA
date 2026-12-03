import { useEffect, useRef, useState } from "react";
import { formatErrorMessage } from "../../api/queries";
import { DesktopApiError } from "../../api/httpClient";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { studioQueries, useStudioMutation } from "../../api/studioQueries";
import { Button, Loading, QueryError } from "../../components/ui";
import { useStudioWorkspace } from "../../state/studioWorkspace";
import { planningAgentTypes, type RoomDetail } from "../../types/studio";
import { messageTask, remapMemberIDs, scanMentions } from "./composerModel";
import { MentionEditor } from "./MentionEditor";
import { submitPlanDraft } from "./submitPlanDraft";

export function RoomComposer({ room, agents }: RoomDetail) {
  const sessionID = room.active_session_id;
  const draft = useStudioWorkspace((state) => state.drafts[sessionID] ?? "");
  const setDraft = useStudioWorkspace((state) => state.setDraft);
  const unboundDraft = useStudioWorkspace(
    (state) => state.unboundDrafts[sessionID],
  );
  useEffect(() => {
    if (!unboundDraft) return;
    // A room may be created before its member lookup is interrupted.
    // Resolve the first message once the room view loads those assignments.
    let restored = unboundDraft;
    if (
      scanMentions(unboundDraft).every((mention) =>
        agents.some((agent) => agent.agent_type === mention.agent_id),
      )
    )
      restored = remapMemberIDs(unboundDraft, agents);
    const workspace = useStudioWorkspace.getState();
    workspace.setDraft(sessionID, restored);
    workspace.setUnboundDraft(sessionID, "");
  }, [unboundDraft, sessionID, agents]);
  const submitting = useRef(false);
  const editor = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (useStudioWorkspace.getState().focusNewRoomID === room.id) {
      editor.current?.focus();
      useStudioWorkspace.setState({ focusNewRoomID: "" });
    }
  }, [room.id]);
  const [hostPrompt, setHostPrompt] = useState("");
  const [submissionID, setSubmissionID] = useState("");
  const client = useQueryClient();
  const planning = useQuery(studioQueries.planning(sessionID, submissionID));
  const planningHost = agents.find((agent) => agent.id === planning.data);
  const catalog = useQuery({
    ...studioQueries.catalog(),
    enabled: Boolean(hostPrompt),
  });
  const plannerTypes = planningAgentTypes(catalog.data?.agents);
  const planners = agents.filter((agent) => plannerTypes.has(agent.agent_type));
  const mentions = scanMentions(draft);
  const missingMember = mentions.some(
    (mention) => !agents.some((member) => member.id === mention.agent_id),
  );
  const hasTask = Boolean(messageTask(draft, mentions));
  const send = useStudioMutation(async (temporaryHostID?: string) => {
    try {
      await submitPlanDraft(room, draft, {
        temporaryHostID,
        onSubmitting: (id) => {
          // A failed submission keeps its ID for retries, but activity starts anew.
          client.removeQueries({
            queryKey: studioQueries.planning(sessionID, id).queryKey,
            exact: true,
          });
          setSubmissionID(id);
        },
      });
    } catch (error) {
      if (
        error instanceof DesktopApiError &&
        error.service === "studio" &&
        error.status === 409 &&
        error.code === 10012
      ) {
        setHostPrompt(error.message || "这次请谁安排？");
        return;
      }
      throw error;
    } finally {
      setSubmissionID("");
    }
    setHostPrompt("");
    if (useStudioWorkspace.getState().drafts[sessionID] === draft)
      setDraft(sessionID, "");
  });
  const canSend =
    agents.length > 0 && hasTask && !missingMember && !send.isPending;
  function sendDraft(hostID?: string) {
    if (!canSend || submitting.current || (hostPrompt && !hostID)) return;
    submitting.current = true;
    send.mutate(hostID, {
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
      <MentionEditor
        editorRef={editor}
        label="协作消息"
        value={draft}
        members={agents}
        disabled={!agents.length}
        readOnly={send.isPending}
        onChange={(value) => {
          setHostPrompt("");
          setDraft(sessionID, value);
        }}
        onSend={sendDraft}
        placeholder={
          agents.length ? "输入任务，键入 @ 选择成员…" : "先添加协作智能体"
        }
      />
      <div className="composer-actions">
        {missingMember && (
          <span role="alert">消息中有不可用的成员，请重新选择标签。</span>
        )}
        {hostPrompt && (
          <div
            className="composer-host-choice"
            role="group"
            aria-label="选择本次主持人"
          >
            <span role="status">{hostPrompt}</span>
            {catalog.isPending ? (
              <Loading />
            ) : catalog.isError ? (
              <QueryError
                error={catalog.error}
                retry={() => void catalog.refetch()}
              />
            ) : planners.length === 0 ? (
              <span>暂无可用主持人，可在消息中直接 @ 成员。</span>
            ) : (
              planners.map((agent) => (
                <Button
                  key={agent.id}
                  disabled={!canSend}
                  onClick={() => sendDraft(agent.id)}
                >
                  {agent.display_name}
                </Button>
              ))
            )}
            <Button
              variant="ghost"
              disabled={send.isPending}
              onClick={() => {
                setHostPrompt("");
                send.reset();
                editor.current?.focus();
              }}
            >
              返回编辑
            </Button>
          </div>
        )}
        {send.isPending && (
          <span role="status">
            {planningHost
              ? planningHost.display_name + " 正在拟定分工…"
              : "正在提交…"}
          </span>
        )}
        {!hostPrompt && (
          <Button
            type="submit"
            variant="primary"
            busy={send.isPending}
            disabled={!canSend}
            aria-label="发送协作消息"
          >
            发送
          </Button>
        )}
      </div>
      {send.isError && (
        <p role="alert" className="error-message">
          {formatErrorMessage(send.error)}
        </p>
      )}
    </form>
  );
}
