import type { RoomAgent, MessageInput } from "../../types/studio";

export type AddressMember = Pick<
  RoomAgent,
  "id" | "display_name" | "agent_type"
>;

const addressBoundary = /^[\s\p{Script=Han}]/u;

function splitAddress(content: string, members: AddressMember[]) {
  const addresses = [
    { id: null, name: "全部" },
    ...members.flatMap((member) =>
      [
        member.display_name,
        member.agent_type,
        ...(member.agent_type === "deepseek-harness" ? ["DeepSeek"] : []),
      ]
        .filter(Boolean)
        .map((name) => ({ id: member.id, name })),
    ),
  ].sort((a, b) => b.name.length - a.name.length);
  function match(text: string) {
    if (!text.startsWith("@")) return;
    return addresses.find(({ name }) => {
      const end = 1 + name.length;
      return (
        text.slice(1, end).toLowerCase() === name.toLowerCase() &&
        (text.length === end || addressBoundary.test(text.slice(end)))
      );
    });
  }
  const ids = new Set<string>();
  let all = false;
  let body = content;
  let address = match(body);
  while (address) {
    if (address.id === null) all = true;
    else ids.add(address.id);
    const tail = body.slice(1 + address.name.length);
    // Only addresses on the same line can extend the routing prefix.
    const gap = /^[ \t]+(?=@)/u.exec(tail);
    address = gap ? match(tail.slice(gap[0].length)) : undefined;
    body =
      address && gap
        ? tail.slice(gap[0].length)
        : tail.replace(/^(?:\r\n|\s)/u, "");
  }
  return {
    body,
    agent_ids: all ? [] : [...ids],
    mention_all: all || !ids.size,
  };
}

export function chatDraft(
  content: string,
  members: AddressMember[],
): MessageInput {
  const { body, agent_ids, mention_all } = splitAddress(content, members);
  return {
    content_markdown: /^@\s*$/u.test(body) ? "" : body,
    agent_ids,
    mention_all,
    no_file_edit_requested: false,
  };
}

export function addressCompletion(
  content: string,
  cursor: number,
  members: AddressMember[],
) {
  const before = content.slice(0, cursor);
  const start = before.lastIndexOf("@");
  if (
    start < 0 ||
    /[\r\n]/u.test(before) ||
    (content[cursor] && !addressBoundary.test(content.slice(cursor)))
  )
    return null;
  if (start > 0) {
    const prefix = before.slice(0, start);
    if (
      !prefix.trimEnd() ||
      !/[ \t]$/u.test(prefix) ||
      splitAddress(prefix.trimEnd(), members).body !== ""
    )
      return null;
  }
  return { start, query: before.slice(start + 1) };
}
