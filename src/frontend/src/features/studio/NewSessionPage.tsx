import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { FolderOpen } from "lucide-react";
import { studioQueries } from "../../api/studioQueries";
import { studioApi } from "../../api/studioApi";
import { formatErrorMessage } from "../../api/queries";
import { Button, Loading, QueryError } from "../../components/ui";
import { useStudioWorkspace } from "../../state/studioWorkspace";
import type {
  RoomAgentInput,
  StudioAgentType,
  StudioProject,
} from "../../types/studio";
import { toast } from "sonner";
import { supportsNativeTUI, supportsStudio } from "../../types/studio";
import { submitChatMessage } from "./submitChatMessage";
import { chatDraft } from "./composerModel";

import { AddressedTextarea } from "./AddressedTextarea";

export function NewSessionPage({
  projects,
  initial,
  openProject,
}: {
  projects: StudioProject[];
  initial: string;
  openProject: () => void;
}) {
  const [projectID, setProjectID] = useState(initial || projects[0]?.id || "");
  const [title, setTitle] = useState("");
  const [message, setMessage] = useState("");
  const [agents, setAgents] = useState<Record<StudioAgentType, RoomAgentInput>>(
    {},
  );
  const catalog = useQuery(studioQueries.catalog());
  const candidates = catalog.data?.agents.filter(supportsStudio) ?? [];
  const unavailable = Object.values(agents).filter(
    (selected) =>
      !candidates.some(
        (entry) => entry.agent_type === selected.agent_type && entry.available,
      ),
  );
  const members = Object.values(agents).map((agent) => ({
    ...agent,
    id: agent.agent_type,
  }));
  const initialMessage = chatDraft(message, members);
  const client = useQueryClient();
  const create = useMutation({
    mutationFn: async (send: boolean) => {
      const content = initialMessage.content_markdown;
      const room = await studioApi.createRoom(projectID, {
        title:
          title.trim() ||
          Array.from(content.trim().replace(/\s+/g, " "))
            .slice(0, 32)
            .join("") ||
          "新会话",
        agents: Object.values(agents),
      });
      const rooms = studioQueries.rooms(projectID);
      await client.cancelQueries({ queryKey: rooms.queryKey });
      client.setQueryData(rooms.queryKey, (cached) => ({
        rooms: [
          room,
          ...(cached?.rooms ?? []).filter((item) => item.id !== room.id),
        ],
      }));
      try {
        if (send) {
          const detail = await studioApi.room(room.id);
          const ids = initialMessage.agent_ids.map((provider) => {
            const target = detail.agents.find((a) => a.agent_type === provider);
            if (!target) throw new Error("首条消息的接收成员不可用");
            return target.id;
          });
          const draft = { ...initialMessage, agent_ids: ids };
          await submitChatMessage(room.id, draft);
        }
      } catch (error) {
        useStudioWorkspace.getState().setDraft(room.id, message);
        toast.error(
          `会话已创建，首条消息未确认发送：${formatErrorMessage(error)}`,
        );
      } finally {
        const state = useStudioWorkspace.getState();
        state.selectProject(projectID);
        state.selectRoom(room.id);
        void client.invalidateQueries({ queryKey: ["studio"] });
      }
    },
  });
  const canCreate =
    projects.some((item) => item.id === projectID) &&
    Object.values(agents).length > 0 &&
    catalog.isSuccess &&
    unavailable.length === 0;
  return (
    <section className="v3-new-session" aria-label="新建会话">
      <div className="surface v3-new-fields">
        <h2>基础信息</h2>
        <label>
          项目
          <select
            aria-label="项目"
            value={projectID}
            onChange={(event) => setProjectID(event.target.value)}
          >
            {!projects.length && <option value="">未打开项目</option>}
            {projects.map((project) => (
              <option key={project.id} value={project.id}>
                {project.name}
              </option>
            ))}
          </select>
        </label>
        {!projects.length && (
          <Button onClick={openProject}>
            <FolderOpen size={14} />
            添加项目
          </Button>
        )}
        <label>
          会话名称
          <input
            value={title}
            maxLength={100}
            placeholder="选填，默认使用首条消息"
            onChange={(event) => setTitle(event.target.value)}
          />
        </label>
        <div className="v3-first-message">
          <label htmlFor="studio-first-message">首条消息</label>
          <AddressedTextarea
            id="studio-first-message"
            label="首条消息"
            value={message}
            rows={6}
            members={members}
            readOnly={create.isPending}
            onChange={setMessage}
            placeholder="输入消息，默认发给所选成员。可在开头用 @ 指定接收人。"
          />
        </div>
      </div>
      <div className="surface v3-new-people">
        <h2>选择智能体</h2>
        {catalog.isError ? (
          <QueryError
            error={catalog.error}
            retry={() => void catalog.refetch()}
          />
        ) : catalog.isPending ? (
          <Loading />
        ) : (
          <div className="v3-agent-options">
            {!candidates.length && (
              <p role="status">未发现可参与会话的本机 Agent</p>
            )}
            {unavailable.length > 0 && (
              <div role="status">
                已选成员当前不可用：
                {unavailable.map((item) => item.display_name).join("、")}
                <Button
                  onClick={() =>
                    setAgents((previous) => {
                      const next = { ...previous };
                      for (const item of unavailable)
                        delete next[item.agent_type];
                      return next;
                    })
                  }
                >
                  移除不可用成员
                </Button>
              </div>
            )}
            {candidates.map((entry) => {
              const provider = entry.agent_type;
              const draft = agents[provider];
              const isExternal = entry.source && entry.source !== "builtin";
              return (
                <article
                  className="surface v3-agent-option"
                  key={provider}
                  data-selected={Boolean(draft)}
                >
                  <label className="v3-inline-field">
                    <input
                      type="checkbox"
                      checked={Boolean(draft)}
                      disabled={!entry.available || create.isPending}
                      onChange={(event) => {
                        const checked = event.target.checked;
                        setAgents((previous) => {
                          const next = { ...previous };
                          if (checked)
                            next[provider] = {
                              agent_type: provider,
                              display_name: entry.display_name,
                              model_name: "",
                            };
                          else delete next[provider];
                          return next;
                        });
                      }}
                    />
                    <span className="v3-agent-option-title">
                      <strong>{entry.display_name}</strong>
                      <span className="v3-agent-option-meta muted">
                        {[
                          entry.version,
                          isExternal ? "外置插件" : "",
                          supportsNativeTUI(entry) ? "原生终端" : "",
                        ]
                          .filter(Boolean)
                          .join(" · ") || entry.agent_type}
                      </span>
                    </span>
                  </label>
                </article>
              );
            })}
          </div>
        )}
        {Object.keys(agents).some((id) => {
          const entry = candidates.find((item) => item.agent_type === id);
          return entry?.capabilities?.project_register || id === "codex";
        }) && (
          <p className="muted">
            创建会话时将按适配器规则同步项目到本机 CLI 信任目录。
          </p>
        )}
      </div>
      {create.isError && <p role="alert">{formatErrorMessage(create.error)}</p>}
      <div className="button-row">
        <Button
          disabled={!canCreate || create.isPending}
          onClick={() => create.mutate(false)}
        >
          仅创建
        </Button>
        <Button
          variant="primary"
          disabled={
            !canCreate ||
            !initialMessage.content_markdown.trim() ||
            create.isPending
          }
          onClick={() => create.mutate(true)}
        >
          创建并发送
        </Button>
      </div>
    </section>
  );
}
