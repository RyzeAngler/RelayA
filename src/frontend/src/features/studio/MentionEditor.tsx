import { AgentIcon } from "./AgentIcon";
import { useId, useLayoutEffect, useRef, useState } from "react";
import {
  encodeMention,
  mentionCompletion,
  scanMentions,
  type MentionMember,
} from "./composerModel";

function readText(container: Node): string {
  if (container.nodeType === Node.TEXT_NODE) return container.textContent ?? "";
  if (container instanceof HTMLElement) {
    if (container.dataset.mention) return container.dataset.mention;
    if (container.tagName === "BR") return "\n";
  }
  return Array.from(container.childNodes)
    .map((child, index) => {
      const breakBefore =
        index > 0 &&
        child instanceof HTMLElement &&
        ["DIV", "P"].includes(child.tagName);
      return (breakBefore ? "\n" : "") + readText(child);
    })
    .join("");
}

function chip(encoded: string, name: string) {
  const element = document.createElement("span");
  element.className = "mention-chip";
  element.setAttribute("contenteditable", "false");
  element.dataset.mention = encoded;
  element.textContent = "@" + name;
  return element;
}

function richText(content: string) {
  const fragment = document.createDocumentFragment();
  let offset = 0;
  for (const mention of scanMentions(content)) {
    fragment.append(
      content.slice(offset, mention.start),
      chip(content.slice(mention.start, mention.end), mention.display_name),
    );
    offset = mention.end;
  }
  fragment.append(content.slice(offset));
  return fragment;
}

function insertContent(range: Range, fragment: DocumentFragment) {
  const selection = window.getSelection();
  selection?.removeAllRanges();
  selection?.addRange(range);
  const wrapper = document.createElement("div");
  wrapper.append(fragment);
  // insertHTML participates in Chromium’s native undo stack. All markup here
  // comes from locally constructed text nodes and non-editable mention spans.
  if (!document.execCommand?.("insertHTML", false, wrapper.innerHTML)) {
    range.deleteContents();
    const inserted = document.createDocumentFragment();
    inserted.append(...wrapper.childNodes);
    const last = inserted.lastChild;
    range.insertNode(inserted);
    if (last) range.setStartAfter(last);
    range.collapse(true);
    selection?.removeAllRanges();
    selection?.addRange(range);
  }
}

interface Props {
  id?: string;
  editorRef?: React.RefObject<HTMLDivElement | null>;
  label: string;
  placeholder: string;
  value: string;
  members: MentionMember[];
  disabled?: boolean;
  readOnly?: boolean;
  onChange: (value: string) => void;
  onSend?: () => void;
}

export function MentionEditor({
  id,
  label,
  placeholder,
  editorRef,
  value,
  members,
  disabled,
  readOnly,
  onChange,
  onSend,
}: Props) {
  const ownRef = useRef<HTMLDivElement>(null);
  const editor = editorRef ?? ownRef;
  const replacement = useRef<Range | null>(null);
  const composing = useRef(false);
  const listID = useId();
  const [query, setQuery] = useState<string | null>(null);
  const [index, setIndex] = useState(0);
  const choices =
    query === null
      ? []
      : members.filter(
          (member) =>
            member.display_name.toLowerCase().startsWith(query.toLowerCase()) ||
            member.agent_type.toLowerCase().startsWith(query.toLowerCase()),
        );
  const active = choices.length ? index % choices.length : 0;

  useLayoutEffect(() => {
    if (editor.current && readText(editor.current) !== value)
      editor.current.replaceChildren(richText(value));
  }, [value]);

  function currentRange() {
    const selection = window.getSelection();
    if (!selection?.rangeCount) return null;
    const range = selection.getRangeAt(0);
    return editor.current?.contains(range.commonAncestorContainer)
      ? range
      : null;
  }
  function updateChoices() {
    replacement.current = null;
    const range = currentRange();
    const node = range?.startContainer;
    if (
      !range?.collapsed ||
      node?.nodeType !== Node.TEXT_NODE ||
      !editor.current ||
      composing.current
    ) {
      setQuery(null);
      return;
    }
    const beforeCaret = range.cloneRange();
    beforeCaret.selectNodeContents(editor.current);
    beforeCaret.setEnd(node, range.startOffset);
    const term = mentionCompletion(readText(beforeCaret.cloneContents()));
    if (term !== null && range.startOffset >= term.length + 1) {
      replacement.current = range.cloneRange();
      replacement.current.setStart(node, range.startOffset - term.length - 1);
      setQuery(term);
    } else setQuery(null);
    setIndex(0);
  }
  function changed() {
    if (editor.current) onChange(readText(editor.current));
    updateChoices();
  }
  function accept(member: MentionMember) {
    const range = replacement.current;
    if (!range || !editor.current?.contains(range.commonAncestorContainer))
      return;
    const fragment = document.createDocumentFragment();
    fragment.append(chip(encodeMention(member), member.display_name), " ");
    insertContent(range, fragment);
    changed();
    setQuery(null);
  }
  return (
    <div className="mention-field">
      <div
        ref={editor}
        id={id}
        className="mention-editor"
        role="textbox"
        contentEditable={!disabled && !readOnly}
        aria-label={label}
        aria-multiline="true"
        aria-readonly={readOnly}
        aria-disabled={disabled}
        aria-autocomplete="list"
        aria-controls={choices.length ? listID : undefined}
        aria-activedescendant={
          choices.length ? listID + "-" + active : undefined
        }
        data-placeholder={placeholder}
        data-empty={!value}
        onInput={changed}
        onCompositionStart={() => {
          composing.current = true;
          setQuery(null);
        }}
        onCompositionEnd={() => {
          composing.current = false;
          changed();
        }}
        onBlur={() => setQuery(null)}
        onClick={updateChoices}
        onKeyUp={(event) => {
          if (["ArrowLeft", "ArrowRight", "Home", "End"].includes(event.key))
            updateChoices();
        }}
        onPaste={(event) => {
          event.preventDefault();
          const range = currentRange();
          if (!range || readOnly || disabled) return;
          insertContent(
            range,
            richText(event.clipboardData.getData("text/plain")),
          );
          changed();
        }}
        onDrop={(event) => event.preventDefault()}
        onCopy={(event) => {
          const range = currentRange();
          if (!range || range.collapsed) return;
          event.preventDefault();
          event.clipboardData.setData(
            "text/plain",
            readText(range.cloneContents()),
          );
        }}
        onKeyDown={(event) => {
          if (
            readOnly ||
            disabled ||
            composing.current ||
            event.nativeEvent.isComposing ||
            event.nativeEvent.keyCode === 229
          )
            return;
          if (choices.length && !event.shiftKey) {
            if (event.key === "Escape") {
              event.preventDefault();
              setQuery(null);
              return;
            }
            if (event.key === "ArrowDown" || event.key === "ArrowUp") {
              event.preventDefault();
              setIndex(
                (active +
                  (event.key === "ArrowDown" ? 1 : -1) +
                  choices.length) %
                  choices.length,
              );
              return;
            }
            if (event.key === "Enter" || event.key === "Tab") {
              event.preventDefault();
              if (!event.repeat) accept(choices[active]);
              return;
            }
          }
          if (event.key === "Enter") {
            event.preventDefault();
            if (!event.shiftKey && onSend) {
              if (!event.repeat) onSend();
            } else {
              const range = currentRange();
              if (range) {
                const fragment = document.createDocumentFragment();
                fragment.append("\n");
                insertContent(range, fragment);
                changed();
              }
            }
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
          {choices.map((member, choiceIndex) => (
            <button
              key={member.id}
              id={listID + "-" + choiceIndex}
              type="button"
              role="option"
              tabIndex={-1}
              aria-selected={active === choiceIndex}
              onMouseDown={(event) => event.preventDefault()}
              onClick={() => accept(member)}
            >
              <AgentIcon type={member.agent_type} size={16} /> @
              {member.display_name}
              {choices.some(
                (other) =>
                  other.id !== member.id &&
                  other.display_name === member.display_name,
              ) && <small> · {member.agent_type}</small>}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}
