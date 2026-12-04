import { useState } from "react";
import { studioApi } from "../../api/studioApi";
import { useStudioMutation } from "../../api/studioQueries";
import { Button, Modal, QueryError } from "../../components/ui";
import {
  DirectoryPickerField,
  FilePickerField,
} from "../../components/PathPickerFields";
export function ServiceRegistrationDialog({
  onClose,
}: {
  onClose: () => void;
}) {
  const [name, setName] = useState("");
  const [command, setCommand] = useState("");
  const [args, setArgs] = useState("");
  const [directory, setDirectory] = useState("");
  const [port, setPort] = useState("");
  const create = useStudioMutation(
    [["studio", "services"]],
    () =>
      studioApi.registerService({
        name: name.trim(),
        command: command.trim(),
        args: args.split(/\r?\n/).filter((value) => value !== ""),
        working_dir: directory.trim(),
        port_hint: port ? Number(port) : 0,
      }),
    onClose,
  );
  return (
    <Modal open title="添加后台服务" onClose={onClose} busy={create.isPending}>
      <form
        className="studio-form"
        onSubmit={(event) => {
          event.preventDefault();
          if (command) create.mutate();
        }}
      >
        <label>
          服务名称
          <input
            autoFocus
            required
            maxLength={120}
            value={name}
            onChange={(event) => setName(event.target.value)}
          />
        </label>
        <FilePickerField
          label="启动命令"
          value={command}
          onChange={setCommand}
          disabled={create.isPending}
        />
        <label>
          启动参数
          <textarea
            rows={3}
            value={args}
            onChange={(event) => setArgs(event.target.value)}
            placeholder="每行一个参数"
          />
        </label>
        <DirectoryPickerField
          label="工作目录"
          value={directory}
          onChange={setDirectory}
          emptyLabel="使用默认工作目录"
          clearLabel="清除工作目录"
          disabled={create.isPending}
        />
        <label>
          健康检查端口
          <input
            inputMode="numeric"
            type="number"
            min={1}
            max={65535}
            value={port}
            onChange={(event) => setPort(event.target.value)}
            placeholder="可选，不填则检查进程状态"
          />
        </label>
        {create.isError && (
          <QueryError error={create.error} retry={() => create.mutate()} />
        )}
        <footer className="dialog-actions">
          <Button onClick={onClose}>返回</Button>
          <Button
            type="submit"
            variant="primary"
            busy={create.isPending}
            disabled={!name.trim() || !command.trim()}
          >
            添加服务
          </Button>
        </footer>
      </form>
    </Modal>
  );
}
