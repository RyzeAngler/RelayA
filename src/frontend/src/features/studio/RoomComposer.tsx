import { fileSession } from "../../api/studioMemory";
import { AgentIcon } from "./AgentIcon";
import { useEffect, useRef, useState } from "react";
import { formatErrorMessage } from "../../api/queries";
import { DesktopApiError } from "../../api/httpClient";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { studioQueries, useStudioMutation } from "../../api/studioQueries";
import { Button, Loading, QueryError } from "../../components/ui";
import { useStudioWorkspace } from "../../state/studioWorkspace";
import { planningAgentTypes, type RoomDetail } from "../../types/studio";
import { encodeMention, messageTask, scanMentions } from "./composerModel";
import { MentionEditor } from "./MentionEditor";
import { submitPlanDraft } from "./submitPlanDraft";

import type { DeliveryMode, DeliverySpec } from "../../types/studioPlans";

export function RoomComposer({ room, agents }: RoomDetail) {
  const sessionID = room.active_session_id;
  const isFileSession = fileSession(sessionID);
  const [deliveryMode, setDeliveryMode] = useState<DeliveryMode>("auto");
  const [outputs, setOutputs] = useState<DeliverySpec[]>([
    { path: "", format: "stage-markdown" },
  ]);
  const draft = useStudioWorkspace((state) => state.drafts[sessionID] ?? "");
  const setDraft = useStudioWorkspace((state) => state.setDraft);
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
  const send = useStudioMutation(
    [
      ["studio", "plans", room.id],
      ["studio", "messages", room.id],
      ["studio", "rooms", room.project_id],
    ],
    async (temporaryHostID?: string) => {
      try {
        await submitPlanDraft(room, draft, {
          temporaryHostID,
          ...(isFileSession && {
            deliveryMode,
            outputs:
              deliveryMode === "files"
                ? outputs.map((o) => ({ ...o, path: o.path.trim() }))
                : undefined,
          }),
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
      if (useStudioWorkspace.getState().drafts[sessionID] === draft) {
        setDraft(sessionID, "");
        setDeliveryMode("auto");
        setOutputs([{ path: "", format: "stage-markdown" }]);
      }
    },
  );
  const canSend =
    agents.length > 0 &&
    hasTask &&
    !missingMember &&
    !send.isPending &&
    (!isFileSession ||
      deliveryMode !== "files" ||
      outputs.every((o) => o.path.trim().length > 0));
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
    <div className="composer-box-wrap">
      <form
        className="composer-box"
        onSubmit={(event) => {
          event.preventDefault();
          sendDraft();
        }}
      >
        {isFileSession && (
          <div className="delivery-options">
            <label>
              交付方式{" "}
              <select
                className="select"
                value={deliveryMode}
                disabled={send.isPending}
                onChange={(e) =>
                  setDeliveryMode(e.target.value as DeliveryMode)
                }
              >
                <option value="auto">自动识别</option>
                <option value="chat">普通问答</option>
                <option value="files">指定文件</option>
              </select>
            </label>
            {deliveryMode === "files" && (
              <>
                {outputs.map((item, i) => (
                  <div key={i} className="delivery-file-spec">
                    <input
                      className="input"
                      aria-label={`交付文件 ${i + 1}`}
                      placeholder="成员目录内的文件名"
                      value={item.path}
                      disabled={send.isPending}
                      onChange={(e) =>
                        setOutputs(
                          outputs.map((v, j) =>
                            j === i ? { ...v, path: e.target.value } : v,
                          ),
                        )
                      }
                    />
                    <select
                      className="select"
                      aria-label={`文件格式 ${i + 1}`}
                      value={item.format}
                      disabled={send.isPending}
                      onChange={(e) =>
                        setOutputs(
                          outputs.map((v, j) =>
                            j === i
                              ? {
                                  ...v,
                                  format: e.target
                                    .value as DeliverySpec["format"],
                                }
                              : v,
                          ),
                        )
                      }
                    >
                      <option value="stage-markdown">阶段 Markdown</option>
                      <option value="raw">原样文件</option>
                      <option value="json">JSON</option>
                    </select>
                    {outputs.length > 1 && (
                      <button
                        type="button"
                        disabled={send.isPending}
                        onClick={() =>
                          setOutputs(outputs.filter((_, j) => j !== i))
                        }
                      >
                        移除
                      </button>
                    )}
                  </div>
                ))}
                <button
                  type="button"
                  disabled={send.isPending}
                  onClick={() =>
                    setOutputs([
                      ...outputs,
                      { path: "", format: "stage-markdown" },
                    ])
                  }
                >
                  添加文件
                </button>
              </>
            )}
          </div>
        )}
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
            agents.length
              ? "输入任务，键入 @ 选择成员...（Enter 发送）"
              : "先添加协作智能体"
          }
        />
        <div
          style={{
            display: "flex",
            justifyContent: "space-between",
            alignItems: "center",
            gap: 5,
            flexWrap: "wrap",
          }}
        >
          <div style={{ display: "flex", gap: 5, flexWrap: "wrap" }}>
            {agents.map((agent) => (
              <button
                type="button"
                key={agent.id}
                className="chip-btn"
                data-at={agent.id}
                disabled={send.isPending}
                onClick={() => {
                  setHostPrompt("");
                  setDraft(
                    sessionID,
                    draft +
                      (draft && !/\s$/.test(draft) ? " " : "") +
                      encodeMention(agent) +
                      " ",
                  );
                  editor.current?.focus();
                }}
              >
                <AgentIcon type={agent.agent_type} size={12} />@
                {agent.display_name}
              </button>
            ))}
          </div>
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
                    <AgentIcon type={agent.agent_type} size={16} />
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
            <button
              id="btnSend"
              type="submit"
              className="btn-primary"
              style={{ height: 24, fontSize: 11.5 }}
              aria-busy={send.isPending || undefined}
              disabled={!canSend}
              aria-label="发送协作消息"
            >
              发送
            </button>
          )}
        </div>
        {send.isError && (
          <p role="alert" className="error-message">
            {formatErrorMessage(send.error)}
          </p>
        )}
      </form>
    </div>
  );
}
