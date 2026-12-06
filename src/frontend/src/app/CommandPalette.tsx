import { useMemo, useState } from "react";
import { Dialog } from "@base-ui/react/dialog";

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
  const [keyboardSelection, setKeyboardSelection] = useState(false);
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
    <Dialog.Root
      open
      onOpenChange={(open) => {
        if (!open) close();
      }}
    >
      <Dialog.Portal>
        <Dialog.Viewport className="backdrop open">
          <Dialog.Popup
            className="modal-box command-palette"
            aria-label="命令面板"
          >
            <input
              aria-label="搜索命令或会话"
              placeholder="搜索项目、会话或切换空间..."
              value={search}
              autoFocus
              onChange={(event) => {
                setSearch(event.target.value);
                setSelected(0);
                setKeyboardSelection(false);
              }}
              onKeyDown={(event) => {
                if (event.nativeEvent.isComposing || !matches.length) return;
                if (event.key === "ArrowDown" || event.key === "ArrowUp") {
                  event.preventDefault();
                  setKeyboardSelection(true);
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
            <div className="command-results" aria-label="命令列表">
              {matches.map((command, index) => (
                <button
                  type="button"
                  key={command.id}
                  className="room-item"
                  data-selected={keyboardSelection && activeIndex === index}
                  onClick={() => execute(command)}
                >
                  <span className="room-title">{command.label}</span>
                  {command.hint && (
                    <span className="hub-meta">{command.hint}</span>
                  )}
                </button>
              ))}
              {!matches.length && <p className="muted">没有匹配结果</p>}
            </div>
          </Dialog.Popup>
        </Dialog.Viewport>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
