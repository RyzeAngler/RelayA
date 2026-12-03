import { useMemo, useState } from "react";
import { Search } from "lucide-react";
import { Modal } from "../components/ui";

export interface WorkspaceCommand {
  id: string;
  label: string;
  hint?: string;
  run: () => void;
}

export function CommandPalette({
  commands,
  close,
}: {
  commands: WorkspaceCommand[];
  close: () => void;
}) {
  const [search, setSearch] = useState("");
  const [selected, setSelected] = useState(0);
  const matches = useMemo(() => {
    const query = search.trim().toLocaleLowerCase();
    return commands.filter(({ label, hint }) =>
      `${label} ${hint ?? ""}`.toLocaleLowerCase().includes(query),
    );
  }, [commands, search]);
  const execute = (command: WorkspaceCommand | undefined) => {
    if (!command) return;
    close();
    command.run();
  };
  const activeIndex = Math.min(selected, matches.length - 1);
  return (
    <Modal open title="命令面板" onClose={close} className="v3-command-palette">
      <label className="v3-command-search">
        <Search size={16} />
        <input
          aria-label="搜索命令或会话"
          placeholder="搜索命令或会话…"
          value={search}
          autoFocus
          onChange={(event) => {
            setSearch(event.target.value);
            setSelected(0);
          }}
          onKeyDown={(event) => {
            if (event.nativeEvent.isComposing || !matches.length) return;
            if (event.key === "ArrowDown" || event.key === "ArrowUp") {
              event.preventDefault();
              const direction = event.key === "ArrowDown" ? 1 : -1;
              setSelected(
                (activeIndex + direction + matches.length) % matches.length,
              );
            }
            if (event.key === "Enter") {
              event.preventDefault();
              execute(matches[activeIndex]);
            }
          }}
        />
      </label>
      <div className="v3-command-results" aria-label="命令列表">
        {matches.map((command, index) => (
          <button
            type="button"
            key={command.id}
            data-selected={activeIndex === index}
            onClick={() => execute(command)}
          >
            <span>{command.label}</span>
            <small>{command.hint}</small>
          </button>
        ))}
        {!matches.length && <p className="muted">没有匹配结果</p>}
      </div>
    </Modal>
  );
}
