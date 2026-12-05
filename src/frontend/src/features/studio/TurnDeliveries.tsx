import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { studioRuns } from "../../api/studioRuns";
import type { Turn } from "../../types/studioRuns";
import { Loading, QueryError } from "../../components/ui";
import { MessageContent } from "./MessageContent";
import { WorkspaceDialog } from "./WorkspaceDialog";

export function TurnDeliveries({
  roomID,
  turn,
}: {
  roomID: string;
  turn: Turn;
}) {
  const [selected, setSelected] = useState("");
  const receipt = turn.deliveries?.find((file) => file.path === selected);
  const result = useQuery({
    queryKey: [
      "studio",
      "artifact",
      roomID,
      turn.run_id,
      turn.id,
      selected,
      receipt?.sha256,
    ],
    queryFn: ({ signal }) =>
      studioRuns.artifact(roomID, turn.run_id, turn.id, selected, signal),
    enabled: Boolean(receipt),
    retry: false,
  });
  if (!turn.deliveries?.length) return null;
  const format = turn.outputs?.find(
    (o) => o.path === selected || selected.endsWith("/" + o.path),
  )?.format;
  const markdown = format
    ? format === "stage-markdown"
    : /\.md$/i.test(selected);
  const source = result.data?.content ?? "";
  return (
    <div className="turn-files">
      {turn.deliveries.map((file) => (
        <button
          key={file.path}
          className="chip-btn"
          type="button"
          title={file.path}
          data-artifact-path={file.path}
          onClick={() => setSelected(file.path)}
        >
          {file.path.split("/").pop()}
        </button>
      ))}
      {receipt && (
        <WorkspaceDialog
          title={selected.split("/").pop()!}
          onClose={() => setSelected("")}
        >
          <div className="studio-artifact-body">
            {result.isError ? (
              <QueryError
                error={result.error}
                retry={() => void result.refetch()}
              />
            ) : result.isPending ? (
              <Loading label="正在读取文件" />
            ) : markdown ? (
              <MessageContent
                content={source.replace(
                  /^---\r?\n[\s\S]*?\r?\n---(?:\r?\n|$)/,
                  "",
                )}
              />
            ) : (
              <pre>
                <code>{source}</code>
              </pre>
            )}
          </div>
        </WorkspaceDialog>
      )}
    </div>
  );
}
