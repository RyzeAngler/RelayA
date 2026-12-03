import { useId, useRef, useState } from "react";
import { addressCompletion, type AddressMember } from "./composerModel";

interface Props {
  id?: string;
  label: string;
  placeholder: string;
  rows: number;
  value: string;
  members: AddressMember[];
  disabled?: boolean;
  readOnly?: boolean;
  onChange: (value: string) => void;
  onSend?: () => void;
}

export function AddressedTextarea({
  members,
  value,
  onChange,
  onSend,
  label,
  ...props
}: Props) {
  const field = useRef<HTMLTextAreaElement>(null);
  const listID = useId();
  const [cursor, setCursor] = useState(0);
  const [open, setOpen] = useState(false);
  const [composing, setComposing] = useState(false);
  const [index, setIndex] = useState(0);
  const completion =
    open && !composing && !props.readOnly && !props.disabled && members.length
      ? addressCompletion(value, cursor, members)
      : null;
  const choices = completion
    ? ["全部", ...members.map((a) => a.display_name)].filter((name) =>
        name.toLowerCase().startsWith(completion.query.toLowerCase()),
      )
    : [];
  const active = choices.length ? index % choices.length : 0;

  function accept(name: string) {
    const input = field.current;
    if (!input || !completion) return;
    // Reuse an existing separator and leave all following body text intact.
    const tail = value.slice(cursor);
    const suffix = /^\s/u.test(tail) ? "" : " ";
    const replacement = "@" + name + suffix;
    input.focus();
    input.setSelectionRange(completion.start, cursor);
    // Chromium records insertText as one undoable edit in the native textarea.
    if (!input.ownerDocument.execCommand?.("insertText", false, replacement)) {
      input.setRangeText(replacement, completion.start, cursor, "end");
      onChange(input.value);
    }
    const caret =
      completion.start + replacement.length + (/^[ \t]/u.test(tail) ? 1 : 0);
    input.setSelectionRange(caret, caret);
    setCursor(caret);
    setOpen(false);
  }
  return (
    <div className="addressed-textarea">
      <textarea
        {...props}
        ref={field}
        value={value}
        aria-label={label}
        aria-autocomplete="list"
        aria-controls={choices.length ? listID : undefined}
        aria-activedescendant={
          choices.length ? listID + "-" + active : undefined
        }
        onFocus={() => setOpen(true)}
        onBlur={() => setOpen(false)}
        onCompositionStart={() => setComposing(true)}
        onCompositionEnd={() => setComposing(false)}
        onSelect={(e) => setCursor(e.currentTarget.selectionStart)}
        onChange={(e) => {
          onChange(e.currentTarget.value);
          setCursor(e.currentTarget.selectionStart);
          setOpen(true);
          setIndex(0);
        }}
        onKeyDown={(e) => {
          if (
            composing ||
            e.nativeEvent.isComposing ||
            e.nativeEvent.keyCode === 229 ||
            e.shiftKey ||
            e.altKey
          )
            return;
          if (choices.length && e.key === "Escape") {
            e.preventDefault();
            setOpen(false);
          } else if (
            choices.length &&
            (e.key === "ArrowDown" || e.key === "ArrowUp")
          ) {
            e.preventDefault();
            setIndex(
              (active + (e.key === "ArrowDown" ? 1 : -1) + choices.length) %
                choices.length,
            );
          } else if (choices.length && (e.key === "Tab" || e.key === "Enter")) {
            e.preventDefault();
            if (!e.repeat) accept(choices[active]);
          } else if (e.key === "Enter" && onSend) {
            e.preventDefault();
            if (!e.repeat) onSend();
          }
        }}
      />
      {choices.length > 0 && (
        <div
          className="mention-choices"
          id={listID}
          role="listbox"
          aria-label="提及智能体"
        >
          {choices.map((name, i) => (
            <button
              id={listID + "-" + i}
              key={name}
              type="button"
              role="option"
              tabIndex={-1}
              aria-selected={active === i}
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => accept(name)}
            >
              @{name}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}
