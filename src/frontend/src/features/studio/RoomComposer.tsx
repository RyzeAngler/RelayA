import { motion } from "motion/react";
import { GlassSelect } from "../../components/GlassSelect";
import { AgentIcon } from "./AgentIcon";
import { useEffect, useRef, useState } from "react";
import { formatErrorMessage } from "../../api/queries";
import { DesktopApiError } from "../../api/httpClient";
import { useQuery } from "@tanstack/react-query";
import { studioQueries, useStudioMutation } from "../../api/studioQueries";
import { Button, Loading, QueryError } from "../../components/ui";
import { useStudioWorkspace } from "../../state/studioWorkspace";
import { hostAgentTypes, type RoomDetail } from "../../types/studio";
import { encodeMention, messageTask, scanMentions } from "./composerModel";
import { MentionEditor } from "./MentionEditor";
import { submitRun } from "./submitRun";

import type { DeliveryMode, DeliverySpec } from "../../types/studioRuns";

const deliveryModes = [
  { value: "auto", label: "自动识别" },
  { value: "chat", label: "普通问答" },
  { value: "files", label: "指定文件" },
] as const;

const deliveryFormats = [
  { value: "stage-markdown", label: "阶段 Markdown" },
  { value: "raw", label: "原样文件" },
  { value: "json", label: "JSON" },
] as const;

export function RoomComposer({ room, agents }: RoomDetail) {
  const sessionID = room.active_session_id;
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
  const catalog = useQuery({
    ...studioQueries.catalog(),
    enabled: Boolean(hostPrompt),
  });
  const hostTypes = hostAgentTypes(catalog.data?.agents);
  const hosts = agents.filter((agent) => hostTypes.has(agent.agent_type));
  const mentions = scanMentions(draft);
  const missingMember = mentions.some(
    (mention) => !agents.some((member) => member.id === mention.agent_id),
  );
  const hasTask = Boolean(messageTask(draft, mentions));
  const send = useStudioMutation(
    [
      ["studio", "runs", room.id],
      ["studio", "messages", room.id],
      ["studio", "rooms", room.project_id],
    ],
    async (temporaryHostID?: string) => {
      try {
        await submitRun(room, draft, {
          temporaryHostID,
          deliveryMode,
          outputs:
            deliveryMode === "files"
              ? outputs.map((o) => ({ ...o, path: o.path.trim() }))
              : undefined,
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
    (deliveryMode !== "files" ||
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
        <div className="delivery-options">
          <label>
            交付方式{" "}
            <GlassSelect
              label="交付方式"
              value={deliveryMode}
              options={deliveryModes}
              disabled={send.isPending}
              onChange={setDeliveryMode}
            />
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
                  <GlassSelect
                    label={`文件格式 ${i + 1}`}
                    value={item.format}
                    options={deliveryFormats}
                    disabled={send.isPending}
                    onChange={(format) =>
                      setOutputs((current) =>
                        current.map((file, index) =>
                          index === i ? { ...file, format } : file,
                        ),
                      )
                    }
                  />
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
              ) : hosts.length === 0 ? (
                <span>暂无可用主持人，可在消息中直接 @ 成员。</span>
              ) : (
                hosts.map((agent) => (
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
          {send.isPending && <span role="status">正在提交…</span>}
          {!hostPrompt && (
            <motion.button
              whileTap={{ scale: 0.98 }}
              id="btnSend"
              type="submit"
              className="btn-primary"
              style={{ height: 24, fontSize: 11.5 }}
              aria-busy={send.isPending || undefined}
              disabled={!canSend}
              aria-label="发送协作消息"
            >
              发送
            </motion.button>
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
