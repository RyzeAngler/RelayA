import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { formatErrorMessage } from "../../api/queries";
import { memoryKey, studioMemory } from "../../api/studioMemory";
import { useStudioMutation } from "../../api/studioQueries";
import type { StudioRoom, RoomMessage } from "../../types/studio";
import { QueryError } from "../../components/ui";

export function SaveMessageMemory({
  room,
  message,
}: {
  room: StudioRoom;
  message: RoomMessage;
}) {
  const [requestID] = useState(() => crypto.randomUUID());
  const save = useStudioMutation([memoryKey(room)], () =>
    studioMemory.append(room, {
      request_id: requestID,
      content: message.content_markdown,
      source_message_id: message.id,
    }),
  );
  return (
    <>
      <button
        type="button"
        className="chip-btn"
        disabled={save.isPending || save.isSuccess}
        onClick={() => save.mutate()}
      >
        {save.isSuccess ? "已记入共享记忆" : "记入共享记忆"}
      </button>
      {save.isError && <p role="alert">{formatErrorMessage(save.error)}</p>}
    </>
  );
}

export function SharedMemory({ room }: { room: StudioRoom }) {
  const [draft, setDraft] = useState("");
  const [requestID, setRequestID] = useState(() => crypto.randomUUID());
  const query = useQuery({
    queryKey: memoryKey(room),
    queryFn: ({ signal }) => studioMemory.list(room, signal),
  });
  const save = useStudioMutation(
    [memoryKey(room)],
    () =>
      studioMemory.append(room, {
        request_id: requestID,
        content: draft.trim(),
      }),
    () => {
      setDraft("");
      setRequestID(crypto.randomUUID());
    },
  );
  return (
    <section className="shared-memory">
      <h3>共享记忆</h3>
      {query.isError ? (
        <QueryError error={query.error} retry={() => void query.refetch()} />
      ) : query.isPending ? (
        <span role="status">正在读取…</span>
      ) : query.data.entries.length ? (
        <ol>
          {query.data.entries.map((entry, i) => (
            <li key={i}>
              <small>
                {entry.agent === "user" ? "我" : entry.agent} ·{" "}
                <time dateTime={entry.timestamp}>
                  {new Date(entry.timestamp).toLocaleString()}
                </time>
              </small>
              <p>{entry.content}</p>
            </li>
          ))}
        </ol>
      ) : (
        <p className="muted">此会话尚无共享记忆。</p>
      )}
      <form
        onSubmit={(e) => {
          e.preventDefault();
          if (draft.trim() && !save.isPending) save.mutate();
        }}
      >
        <label>
          记录给所有成员
          <textarea
            className="input"
            value={draft}
            disabled={save.isPending}
            onChange={(e) => {
              setDraft(e.target.value);
              setRequestID(crypto.randomUUID());
              save.reset();
            }}
          />
        </label>
        <button
          className="btn-primary"
          type="submit"
          disabled={!draft.trim() || save.isPending}
        >
          记入共享记忆
        </button>
      </form>
      {save.isError && <p role="alert">{formatErrorMessage(save.error)}</p>}
    </section>
  );
}
