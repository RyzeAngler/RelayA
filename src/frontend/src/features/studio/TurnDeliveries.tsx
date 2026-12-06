import { useQuery } from "@tanstack/react-query";
import { studioRuns } from "../../api/studioRuns";
import { DesktopApiError } from "../../api/httpClient";
import type { Turn } from "../../types/studioRuns";
import { Loading, QueryError } from "../../components/ui";
import { MessageContent } from "./MessageContent";
import { WorkspaceDialog } from "./WorkspaceDialog";

export function TurnDeliveries({
  roomID,
  turn,
  reported,
  selected,
  select,
}: {
  roomID: string;
  turn: Turn;
  reported: NonNullable<Turn["reported_files"]>;
  selected: string;
  select: (path: string) => void;
}) {
  const receipt = turn.deliveries?.find((file) => file.path === selected);
  const historical = reported.some(
    (file) => file.path === selected && !file.error,
  );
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
    enabled: Boolean(receipt || historical),
    staleTime: 0,
    gcTime: 0,
    retry: false,
  });
  const format = turn.outputs?.find(
    (o) => o.path === selected || selected.endsWith("/" + o.path),
  )?.format;
  const markdown = format
    ? format === "stage-markdown"
    : /\.md$/i.test(selected);
  const source = result.data?.content ?? "";
  return (
    <div className="turn-files" role="group" aria-label="产出文件">
      <span className="turn-files-label">产出文件</span>
      {turn.deliveries?.map((file) => (
        <button
          key={file.path}
          className="chip-btn"
          type="button"
          title={file.path}
          data-artifact-path={file.path}
          onClick={() => select(file.path)}
        >
          {file.path.split("/").pop()}
        </button>
      ))}
      {reported.map((file) =>
        file.error ? (
          <span key={file.path} className="turn-file-error">
            {file.path.split("/").pop()} · {file.error}
          </span>
        ) : (
          <button
            key={file.path}
            className="chip-btn"
            type="button"
            title={file.path}
            data-artifact-path={file.path}
            onClick={() => select(file.path)}
          >
            预览当前文件 · {file.path.split("/").pop()}
          </button>
        ),
      )}
      {(receipt || historical) && (
        <WorkspaceDialog
          title={selected.split("/").pop()!}
          onClose={() => select("")}
        >
          <div className="studio-artifact-body">
            <p className="artifact-source">
              {historical ? "正在预览磁盘上的当前版本。" : "交付时登记的文件"}
            </p>
            {result.isError ? (
              <QueryError
                error={
                  result.error instanceof DesktopApiError &&
                  result.error.status === 404
                    ? new Error("当前会话中找不到这个文件。")
                    : result.error
                }
                retry={() => void result.refetch()}
              />
            ) : result.isPending || result.isFetching ? (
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
