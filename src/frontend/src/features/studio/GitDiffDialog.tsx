import { useQuery } from "@tanstack/react-query";
import { studioQueries } from "../../api/studioQueries";
import { EmptyState, Loading, Modal, QueryError } from "../../components/ui";

export function GitDiffDialog({
  roomID,
  open,
  onClose,
}: {
  roomID: string;
  open: boolean;
  onClose: () => void;
}) {
  const diff = useQuery(studioQueries.gitDiff(roomID, open));
  const hasChanges = Boolean(
    diff.data?.diff || diff.data?.stat || diff.data?.status?.length,
  );
  return (
    <Modal
      open={open}
      title="项目改动"
      className="studio-diff-dialog"
      onClose={onClose}
    >
      {diff.isPending ? (
        <Loading />
      ) : diff.isError ? (
        <QueryError error={diff.error} retry={() => void diff.refetch()} />
      ) : diff.data?.is_git_repo === false ? (
        <EmptyState title="此项目不是 Git 仓库，没有 Git Diff" />
      ) : hasChanges ? (
        <>
          {diff.data?.truncated && (
            <p className="muted" role="status">
              改动输出超过展示上限，已截断显示。
            </p>
          )}
          <pre className="git-diff-content">
            {[
              diff.data?.status?.length
                ? `变更文件：\n${diff.data.status.join("\n")}`
                : "",
              diff.data?.stat ?? "",
              diff.data?.diff ?? "",
            ]
              .filter(Boolean)
              .join("\n\n")}
          </pre>
        </>
      ) : (
        <EmptyState title="当前没有文件改动" />
      )}
    </Modal>
  );
}
