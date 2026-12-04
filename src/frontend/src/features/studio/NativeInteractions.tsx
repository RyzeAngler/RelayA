import { useMutation, useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { requestStudio } from "../../api/studioApi";
import { QueryError } from "../../components/ui";
import type { RoomAgent } from "../../types/studio";

interface Question {
  id: string;
  question: string;
  detail?: string;
  options?: { label: string; description?: string }[];
  multiSelect?: boolean;
}

interface Interaction {
  id: string;
  agent_id: string;
  kind: "approval" | "questions";
  title: string;
  questions?: Question[];
}

function RequestForm({
  item,
  label,
  endpoint,
  refresh,
}: {
  item: Interaction;
  label: string;
  endpoint: string;
  refresh: () => void;
}) {
  const [selected, setSelected] = useState<Record<string, string[]>>({});
  const [custom, setCustom] = useState<Record<string, string>>({});
  const answer = useMutation({
    mutationFn: (body: unknown) =>
      requestStudio(endpoint, { method: "POST", body }),
    onSuccess: refresh,
  });
  const questions = item.questions ?? [];
  const answers = questions.map(({ id }) => ({
    id,
    selected: selected[id] ?? [],
    custom: custom[id]?.trim() || undefined,
  }));
  return (
    <fieldset disabled={answer.isPending || answer.isSuccess}>
      <legend>
        {label} · {item.title}
      </legend>
      {item.kind === "approval" ? (
        <>
          <button onClick={() => answer.mutate({ outcome: "allowed-once" })}>
            仅允许这一次
          </button>
          <button onClick={() => answer.mutate({ outcome: "rejected" })}>
            拒绝
          </button>
        </>
      ) : (
        <>
          {questions.map((q) => (
            <fieldset key={q.id}>
              <legend>{q.question}</legend>
              {q.detail && <p>{q.detail}</p>}
              {q.options?.map((option) => (
                <label key={option.label}>
                  <input
                    type={q.multiSelect ? "checkbox" : "radio"}
                    name={item.id + q.id}
                    checked={(selected[q.id] ?? []).includes(option.label)}
                    onChange={(e) => {
                      const values = selected[q.id] ?? [];
                      setSelected({
                        ...selected,
                        [q.id]: !q.multiSelect
                          ? [option.label]
                          : e.target.checked
                            ? [...values, option.label]
                            : values.filter((v) => v !== option.label),
                      });
                    }}
                  />
                  {option.label}
                  {option.description && <small> {option.description}</small>}
                </label>
              ))}
              <label>
                填写回答
                <input
                  value={custom[q.id] ?? ""}
                  onChange={(e) =>
                    setCustom({ ...custom, [q.id]: e.target.value })
                  }
                />
              </label>
            </fieldset>
          ))}
          <button
            disabled={
              !answers.length ||
              answers.some((a) => !a.selected.length && !a.custom)
            }
            onClick={() => answer.mutate({ answers })}
          >
            提交回答
          </button>
          <button onClick={() => answer.mutate({ outcome: "cancelled" })}>
            取消回答
          </button>
        </>
      )}
      {answer.isError && <p role="alert">{answer.error.message}</p>}
    </fieldset>
  );
}

export function NativeInteractions({
  room,
  agents,
}: {
  room: string;
  agents: RoomAgent[];
}) {
  const path = "/rooms/" + encodeURIComponent(room) + "/native-interactions";
  const pending = useQuery({
    queryKey: ["studio", "native-interactions", room],
    queryFn: ({ signal }) => requestStudio<Interaction[]>(path, { signal }),
    refetchInterval: 2000,
  });
  if (pending.isError)
    return (
      <QueryError error={pending.error} retry={() => void pending.refetch()} />
    );
  if (!pending.data?.length) return null;
  return (
    <section aria-label="成员等待你的操作">
      {pending.data.map((item) => (
        <RequestForm
          key={item.id}
          item={item}
          label={
            agents.find((a) => a.id === item.agent_id)?.display_name ?? "成员"
          }
          endpoint={path + "/" + encodeURIComponent(item.id) + "/answer"}
          refresh={() => void pending.refetch()}
        />
      ))}
    </section>
  );
}
