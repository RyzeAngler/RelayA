import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Pencil, Plus, Trash2 } from "lucide-react";
import { studioApi } from "../../api/studioApi";
import { studioQueries, useStudioMutation } from "../../api/studioQueries";
import {
  Button,
  Confirm,
  EmptyState,
  IconButton,
  QueryError,
} from "../../components/ui";
import type { ConsensusItem } from "../../types/studio";
import { ConsensusEditor } from "./ConsensusEditor";
export function ConsensusPanel({ projectID }: { projectID: string }) {
  const consensus = useQuery(studioQueries.consensus(projectID));
  const [editor, setEditor] = useState<ConsensusItem | "new" | null>(null);
  const [deleting, setDeleting] = useState<ConsensusItem | null>(null);
  const remove = useStudioMutation(
    [["studio", "consensus", projectID]],
    studioApi.deleteConsensus,
    () => setDeleting(null),
  );
  const labels = {
    goal: "项目目标",
    decision: "已确认方案",
    constraint: "项目约束",
    file_change: "代码改动",
  };
  return (
    <>
      {consensus.isError && (
        <QueryError
          error={consensus.error}
          retry={() => void consensus.refetch()}
        />
      )}
      <div className="context-scroll">
        {(Object.keys(labels) as (keyof typeof labels)[]).map((category) => {
          const items =
            consensus.data?.items.filter(
              (item) => item.category === category,
            ) ?? [];
          return (
            items.length > 0 && (
              <section className="consensus-group" key={category}>
                <h3>{labels[category]}</h3>
                {items.map((item) => (
                  <article key={item.id}>
                    <div className="consensus-item-head">
                      <strong>{item.title}</strong>
                      <span>
                        <IconButton
                          label={`编辑共识 ${item.title}`}
                          onClick={() => setEditor(item)}
                        >
                          <Pencil size={12} />
                        </IconButton>
                        <IconButton
                          label={`删除共识 ${item.title}`}
                          onClick={() => {
                            remove.reset();
                            setDeleting(item);
                          }}
                        >
                          <Trash2 size={12} />
                        </IconButton>
                      </span>
                    </div>
                    <p>{item.content}</p>
                  </article>
                ))}
              </section>
            )
          );
        })}
        {!consensus.isPending &&
          !consensus.isError &&
          !consensus.data?.items.length && (
            <EmptyState title="还没有项目共识" />
          )}
      </div>
      <Button onClick={() => setEditor("new")} disabled={!projectID}>
        <Plus size={14} />
        添加项目共识
      </Button>
      {editor && (
        <ConsensusEditor
          projectID={projectID}
          item={editor === "new" ? undefined : editor}
          onClose={() => setEditor(null)}
        />
      )}
      <Confirm
        open={Boolean(deleting)}
        title={`删除共识「${deleting?.title ?? ""}」？`}
        confirmLabel="删除共识"
        danger
        busy={remove.isPending}
        error={remove.error}
        onClose={() => {
          remove.reset();
          setDeleting(null);
        }}
        onConfirm={() => {
          if (deleting) remove.mutate(deleting.id);
        }}
      />
    </>
  );
}
