import { useMutation } from "@tanstack/react-query";
import { ChevronDown, Download, FileText } from "lucide-react";
import { toast } from "sonner";
import { desktopApi } from "../../api/desktopApi";
import { Button, CopyButton } from "../../components/ui";
import { formatFileAvailability, formatFileSize } from "../../lib/format";
import type { TaskOutcome } from "../../types/api";
import { getOutcomePresentation } from "./outcomePresentation";

export function TaskOutcomeSection({ outcome }: { outcome: TaskOutcome }) {
  const presentation = getOutcomePresentation(outcome);
  return (
    <section className="outcome">
      <header>
        <h3>执行结果</h3>
        {outcome.summary && (
          <CopyButton value={outcome.summary} label="复制结果" />
        )}
      </header>
      {presentation.kind === "failure" ? (
        <div className="result-failure" role="alert">
          <strong>{presentation.heading}</strong>
          <p className="text-content">{presentation.message}</p>
        </div>
      ) : presentation.kind === "summary" ? (
        <p className="text-content">{presentation.heading}</p>
      ) : (
        <p className="muted">{presentation.heading}</p>
      )}
      {outcome.items?.map((item) => (
        <details className="result-item" key={item.id}>
          <summary>
            <FileText size={16} />
            {item.title || item.kind}
            <ChevronDown size={14} />
          </summary>
          <pre>{item.content}</pre>
        </details>
      ))}
      {outcome.artifacts?.map((artifact) => (
        <ResultArtifactRow key={artifact.artifact_id} artifact={artifact} />
      ))}
    </section>
  );
}

function ResultArtifactRow({
  artifact,
}: {
  artifact: NonNullable<TaskOutcome["artifacts"]>[number];
}) {
  const download = useMutation({
    mutationFn: () =>
      desktopApi.downloadArtifact(artifact.artifact_id, artifact.name),
    onSuccess: () => toast.success("文件已开始下载"),
  });
  return (
    <div className="artifact">
      <span className="file-icon">
        <FileText size={20} />
      </span>
      <span className="artifact-name">
        <strong>{artifact.name}</strong>
        <small>
          {formatFileSize(artifact.size_bytes)} ·{" "}
          {formatFileAvailability(artifact.availability)}
        </small>
      </span>
      {artifact.availability === "ready" && (
        <Button
          className="compact"
          busy={download.isPending}
          onClick={() => download.mutate()}
        >
          <Download size={16} />
          下载
        </Button>
      )}
    </div>
  );
}
