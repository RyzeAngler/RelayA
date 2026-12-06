import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { DesktopApiError } from "../../api/httpClient";
import { formatErrorMessage } from "../../api/queries";
import {
  memoryKey,
  studioMemory,
  type MemoryEntry,
} from "../../api/studioMemory";
import type { StudioRoom } from "../../types/studio";

interface EntryChange {
  mode: "edit" | "delete";
  original: MemoryEntry;
  draft: string;
  requestID: string;
}

export function SharedMemoryEntries({
  room,
  entries,
  refresh,
}: {
  room: StudioRoom;
  entries: MemoryEntry[];
  refresh: () => Promise<MemoryEntry[] | undefined>;
}) {
  const [active, setActive] = useState<EntryChange | null>(null);
  const [refreshing, setRefreshing] = useState(false);
  const client = useQueryClient();
  const key = memoryKey(room);
  const change = useMutation({
    mutationFn: (action: EntryChange) => {
      const req = {
        request_id: action.requestID,
        expected_version: action.original.version,
      };
      return action.mode === "delete"
        ? studioMemory.remove(room, action.original.id, req)
        : studioMemory.edit(room, action.original.id, {
            ...req,
            content: action.draft.trim(),
          });
    },
    onSuccess: (receipt, action) => {
      client.setQueryData<{ entries: MemoryEntry[] }>(key, (previous) => {
        if (!previous) return previous;
        return {
          entries: previous.entries.flatMap((entry) => {
            if (entry.id !== receipt.id || entry.version > receipt.version)
              return [entry];
            return receipt.status === "deleted"
              ? []
              : [
                  {
                    ...entry,
                    content: action.draft.trim(),
                    agent: "user",
                    version: receipt.version,
                  },
                ];
          }),
        };
      });
      setActive(null);
      void client.invalidateQueries({ queryKey: key });
    },
  });
  const conflict =
    change.error instanceof DesktopApiError &&
    [404, 409].includes(change.error.status);
  const busy = change.isPending || refreshing;

  function begin(mode: EntryChange["mode"], original: MemoryEntry) {
    change.reset();
    setActive({
      mode,
      original,
      draft: original.content,
      requestID: crypto.randomUUID(),
    });
  }
  async function refreshEntry(action: EntryChange) {
    setRefreshing(true);
    try {
      const latest = await refresh();
      const original = latest?.find((entry) => entry.id === action.original.id);
      if (original) {
        setActive({ ...action, original, requestID: crypto.randomUUID() });
        change.reset();
      }
    } finally {
      setRefreshing(false);
    }
  }
  // A remote deletion must not discard text while the user is editing it.
  const missing =
    active && !entries.some((entry) => entry.id === active.original.id);
  const shown = missing ? [...entries, active.original] : entries;
  if (!shown.length) return <p className="muted">此会话尚无共享记忆。</p>;
  return (
    <ol>
      {shown.map((entry) => {
        const action = active?.original.id === entry.id ? active : null;
        return (
          <li key={entry.id}>
            <small>
              {entry.agent === "user" ? "我" : entry.agent}
              {entry.version > 1 && " · 已编辑"} ·{" "}
              <time dateTime={entry.timestamp}>
                {new Date(entry.timestamp).toLocaleString()}
              </time>
            </small>
            <p>{entry.content}</p>
            {action ? (
              <form
                onSubmit={(event) => {
                  event.preventDefault();
                  if (
                    !busy &&
                    !conflict &&
                    !missing &&
                    (action.mode === "delete" || action.draft.trim())
                  )
                    change.mutate(action);
                }}
              >
                {action.mode === "edit" ? (
                  <label>
                    编辑共享记忆
                    <textarea
                      className="input"
                      autoFocus
                      disabled={busy}
                      value={action.draft}
                      onChange={(event) => {
                        setActive({
                          ...action,
                          draft: event.target.value,
                          requestID: crypto.randomUUID(),
                        });
                        if (!conflict) change.reset();
                      }}
                    />
                  </label>
                ) : (
                  <span>确定删除这条共享记忆？</span>
                )}
                {missing && <span role="status">这条共享记忆已被删除。</span>}
                {change.isError && (
                  <div role="alert">
                    {formatErrorMessage(change.error)}
                    {conflict && !missing && (
                      <>
                        {" "}
                        请刷新并核对当前内容。{" "}
                        <button
                          type="button"
                          className="chip-btn"
                          disabled={busy}
                          onClick={() => void refreshEntry(action)}
                        >
                          刷新条目
                        </button>
                      </>
                    )}
                  </div>
                )}
                <div className="memory-actions">
                  <button
                    type="submit"
                    className={
                      action.mode === "edit"
                        ? "btn-primary"
                        : "chip-btn memory-remove"
                    }
                    disabled={
                      busy ||
                      conflict ||
                      Boolean(missing) ||
                      (action.mode === "edit" && !action.draft.trim())
                    }
                  >
                    {action.mode === "edit" ? "保存" : "确认删除"}
                  </button>
                  <button
                    type="button"
                    className="chip-btn"
                    disabled={busy}
                    onClick={() => {
                      setActive(null);
                      change.reset();
                    }}
                  >
                    取消
                  </button>
                </div>
              </form>
            ) : (
              <div className="memory-actions">
                <button
                  type="button"
                  className="chip-btn"
                  disabled={Boolean(active)}
                  onClick={() => begin("edit", entry)}
                >
                  编辑
                </button>
                <button
                  type="button"
                  className="chip-btn"
                  disabled={Boolean(active)}
                  onClick={() => begin("delete", entry)}
                >
                  删除
                </button>
              </div>
            )}
          </li>
        );
      })}
    </ol>
  );
}
