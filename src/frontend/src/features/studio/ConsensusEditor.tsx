import { useState } from "react";
import { studioApi } from "../../api/studioApi";
import { useStudioMutation } from "../../api/studioQueries";
import { Button, Modal, QueryError } from "../../components/ui";
import type { ConsensusCategory, ConsensusItem } from "../../types/studio";
export function ConsensusEditor({
  projectID,
  item,
  onClose,
}: {
  projectID: string;
  item?: ConsensusItem;
  onClose: () => void;
}) {
  const [title, setTitle] = useState(item?.title ?? "");
  const [content, setContent] = useState(item?.content ?? "");
  const [category, setCategory] = useState<ConsensusCategory>(
    item?.category ?? "decision",
  );
  const save = useStudioMutation(
    [["studio", "consensus", projectID]],
    () => {
      const input = {
        title: title.trim(),
        content: content.trim(),
        category,
      };
      return item
        ? studioApi.updateConsensus(item.id, {
            ...input,
            revision: item.revision,
          })
        : studioApi.addConsensus(projectID, input);
    },
    onClose,
  );
  const isEdit = Boolean(item);
  return (
    <Modal
      open
      title={isEdit ? "编辑项目共识" : "记入项目共识"}
      onClose={onClose}
      busy={save.isPending}
    >
      <form
        className="studio-form"
        onSubmit={(event) => {
          event.preventDefault();
          save.mutate();
        }}
      >
        <label>
          类别
          <select
            value={category}
            onChange={(event) =>
              setCategory(event.target.value as ConsensusCategory)
            }
          >
            <option value="goal">项目目标</option>
            <option value="decision">已确认方案</option>
            <option value="constraint">项目约束</option>
            <option value="file_change">代码改动</option>
          </select>
        </label>
        <label>
          标题
          <input
            autoFocus
            required
            value={title}
            onChange={(event) => setTitle(event.target.value)}
            maxLength={160}
          />
        </label>
        <label>
          内容
          <textarea
            required
            rows={6}
            value={content}
            onChange={(event) => setContent(event.target.value)}
          />
        </label>
        {save.isError && (
          <QueryError error={save.error} retry={() => save.mutate()} />
        )}
        <footer className="dialog-actions">
          <Button onClick={onClose}>返回</Button>
          <Button
            type="submit"
            variant="primary"
            busy={save.isPending}
            disabled={!title.trim() || !content.trim()}
          >
            {isEdit ? "保存共识" : "记入项目共识"}
          </Button>
        </footer>
      </form>
    </Modal>
  );
}
