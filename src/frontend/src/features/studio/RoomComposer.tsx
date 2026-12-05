import { motion } from "motion/react";
import { FileText, Paperclip, X } from "lucide-react";
import { AgentIcon } from "./AgentIcon";
import { useEffect, useRef, useState } from "react";
import { formatErrorMessage } from "../../api/queries";
import { DesktopApiError } from "../../api/httpClient";
import { useQuery } from "@tanstack/react-query";
import { studioQueries, useStudioMutation } from "../../api/studioQueries";
import { Button, Loading, QueryError } from "../../components/ui";
import { getDesktopBridge } from "../../lib/desktopBridge";
import { useStudioWorkspace } from "../../state/studioWorkspace";
import { hostAgentTypes, type RoomDetail } from "../../types/studio";
import { encodeMention, messageTask, scanMentions } from "./composerModel";
import { MentionEditor } from "./MentionEditor";
import { submitRun } from "./submitRun";

interface ComposerAttachment {
  id: string;
  name: string;
  path?: string;
  size?: number;
  content?: string;
}

const MAX_INLINE_ATTACHMENT_BYTES = 64 * 1024;

function baseName(filePath: string): string {
  const parts = filePath.split(/[/\\]/).filter(Boolean);
  return parts.at(-1) || filePath;
}

function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

function buildSubmissionText(
  draft: string,
  attachments: ComposerAttachment[],
): string {
  if (!attachments.length) return draft;
  const trimmed = draft.trimEnd();
  const blocks = attachments.map((item) => {
    if (item.path) return `- \`${item.path}\``;
    if (item.content !== undefined) {
      return `### 附件：${item.name}\n\n\`\`\`\n${item.content}\n\`\`\``;
    }
    return `- \`${item.name}\``;
  });
  const section = `附件文件：\n${blocks.join("\n")}`;
  return trimmed ? `${trimmed}\n\n${section}` : section;
}

export function RoomComposer({ room, agents }: RoomDetail) {
  const sessionID = room.active_session_id;
  const [attachments, setAttachments] = useState<ComposerAttachment[]>([]);
  const [attachError, setAttachError] = useState("");
  const [pickingFile, setPickingFile] = useState(false);
  const [dragOver, setDragOver] = useState(false);
  const draft = useStudioWorkspace((state) => state.drafts[sessionID] ?? "");
  const setDraft = useStudioWorkspace((state) => state.setDraft);
  const submitting = useRef(false);
  const editor = useRef<HTMLDivElement>(null);
  const fileInput = useRef<HTMLInputElement>(null);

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
  const payloadText = buildSubmissionText(draft, attachments);

  async function ingestBrowserFiles(fileList: FileList | null) {
    const incoming = Array.from(fileList ?? []);
    if (!incoming.length) return;
    setAttachError("");
    const added: ComposerAttachment[] = [];
    const rejected: string[] = [];

    for (const file of incoming) {
      const electronPath = (file as File & { path?: string }).path;
      if (electronPath) {
        added.push({
          id: `${electronPath}:${file.size}`,
          name: file.name || baseName(electronPath),
          path: electronPath,
          size: file.size,
        });
        continue;
      }
      if (file.size > MAX_INLINE_ATTACHMENT_BYTES) {
        rejected.push(
          `${file.name}（超过 64 KB，请在桌面端通过文件选择器附加）`,
        );
        continue;
      }
      try {
        const text = await file.text();
        if (text.includes("\u0000")) {
          rejected.push(
            `${file.name}（二进制文件请在桌面端通过文件选择器附加）`,
          );
          continue;
        }
        added.push({
          id: `${file.name}:${file.size}:${file.lastModified}`,
          name: file.name,
          size: file.size,
          content: text,
        });
      } catch {
        rejected.push(`${file.name}（读取失败）`);
      }
    }

    if (added.length) {
      setAttachments((current) => {
        const seen = new Set(current.map((item) => item.id));
        return [...current, ...added.filter((item) => !seen.has(item.id))];
      });
    }
    if (rejected.length) {
      setAttachError(`以下文件未能附加：${rejected.join("、")}`);
    }
  }

  async function handleAttachClick() {
    setAttachError("");
    const selectFile = getDesktopBridge()?.selectFile;
    if (!selectFile) {
      fileInput.current?.click();
      return;
    }
    setPickingFile(true);
    try {
      const selectedPath = await selectFile({ title: "添加附件文件" });
      if (!selectedPath) return;
      setAttachments((current) => {
        if (current.some((item) => item.path === selectedPath)) return current;
        return [
          ...current,
          {
            id: selectedPath,
            name: baseName(selectedPath),
            path: selectedPath,
          },
        ];
      });
      editor.current?.focus();
    } catch (cause) {
      setAttachError(
        cause instanceof Error ? cause.message : "无法打开系统文件选择器",
      );
    } finally {
      setPickingFile(false);
    }
  }

  const send = useStudioMutation(
    [
      ["studio", "runs", room.id],
      ["studio", "messages", room.id],
      ["studio", "rooms", room.project_id],
    ],
    async (temporaryHostID?: string) => {
      try {
        await submitRun(room, payloadText, {
          temporaryHostID,
          deliveryMode: "chat",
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
      setAttachError("");
      if (useStudioWorkspace.getState().drafts[sessionID] === draft) {
        setDraft(sessionID, "");
        setAttachments([]);
      }
    },
  );

  const canSend =
    agents.length > 0 &&
    (hasTask || attachments.length > 0) &&
    !missingMember &&
    !send.isPending;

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
        className={`composer-box${dragOver ? " drag-over" : ""}`}
        onDragOver={(event) => {
          event.preventDefault();
          if (!dragOver) setDragOver(true);
        }}
        onDragLeave={(event) => {
          if (!event.currentTarget.contains(event.relatedTarget as Node | null))
            setDragOver(false);
        }}
        onDrop={(event) => {
          event.preventDefault();
          setDragOver(false);
          void ingestBrowserFiles(event.dataTransfer.files);
        }}
        onSubmit={(event) => {
          event.preventDefault();
          sendDraft();
        }}
      >
        <input
          ref={fileInput}
          type="file"
          multiple
          hidden
          aria-hidden="true"
          tabIndex={-1}
          onChange={(event) => {
            void ingestBrowserFiles(event.target.files);
            event.target.value = "";
          }}
        />
        {attachments.length > 0 && (
          <div className="composer-attachments" aria-label="已附加文件">
            {attachments.map((item) => (
              <span
                key={item.id}
                className="attach-chip"
                title={item.path || item.name}
              >
                <FileText size={12} aria-hidden />
                <span className="attach-chip-name">{item.name}</span>
                {item.size !== undefined && (
                  <small className="mono">{formatBytes(item.size)}</small>
                )}
                <button
                  type="button"
                  aria-label={`移除附件 ${item.name}`}
                  disabled={send.isPending}
                  onClick={() =>
                    setAttachments((current) =>
                      current.filter((entry) => entry.id !== item.id),
                    )
                  }
                >
                  <X size={11} aria-hidden />
                </button>
              </span>
            ))}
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
              ? "输入任务，键入 @ 选择成员，或拖入附件...（Enter 发送）"
              : "先添加协作智能体"
          }
        />
        <div className="composer-foot">
          <div className="composer-tools-left">
            <button
              type="button"
              className="attach-btn has-tip tip-bottom"
              data-tip="添加附件"
              aria-label="添加附件"
              disabled={!agents.length || send.isPending || pickingFile}
              onClick={() => void handleAttachClick()}
            >
              <Paperclip size={13.5} aria-hidden />
            </button>
            {agents.length > 0 && (
              <span className="composer-vdiv" aria-hidden="true" />
            )}
            <div className="composer-mentions">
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
          </div>
          {missingMember && (
            <span role="alert" className="error-message">
              消息中有不可用的成员，请重新选择标签。
            </span>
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
          {send.isPending && (
            <span role="status" className="muted" style={{ fontSize: 12 }}>
              正在提交…
            </span>
          )}
          {!hostPrompt && (
            <motion.button
              whileTap={{ scale: 0.97 }}
              id="btnSend"
              type="submit"
              className="btn-primary composer-send-btn"
              aria-busy={send.isPending || undefined}
              disabled={!canSend}
              aria-label="发送协作消息"
            >
              发送
            </motion.button>
          )}
        </div>
        {(attachError || send.isError) && (
          <p role="alert" className="error-message">
            {attachError || formatErrorMessage(send.error)}
          </p>
        )}
      </form>
    </div>
  );
}
