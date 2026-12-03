import type { RoomAgent } from "../../types/studio";
import type { MentionToken } from "../../types/studioPlans";

export type MentionMember = Pick<
  RoomAgent,
  "id" | "display_name" | "agent_type"
>;
export const encodeMention = (member: MentionMember) =>
  `@{${member.id}:${member.display_name.replace(/\}/gu, "｝").replace(/[\r\n]+/gu, " ")}}`;

function updateFence(line: string, fence: string) {
  const marker = /^ *(`{3,}|~{3,})([\s\S]*)$/u.exec(line);
  if (!marker) return fence;
  if (!fence) return marker[1];
  return marker[1].startsWith(fence) && !marker[2].trim() ? "" : fence;
}

// JavaScript string offsets count UTF-16 code units, matching the wire contract.
export function scanMentions(content: string): MentionToken[] {
  const mentions: MentionToken[] = [];
  let fence = "";
  let offset = 0;
  let prefixEnd = 0;
  for (const line of content.split("\n")) {
    const nextFence = updateFence(line, fence);
    if (!fence && !nextFence) {
      for (const match of line.matchAll(
        /@\{([a-zA-Z0-9_-]+):([^}\r\n]+)\}/gu,
      )) {
        const start = offset + match.index;
        const end = start + match[0].length;
        const leading = /^[ \t]*$/u.test(content.slice(prefixEnd, start));
        mentions.push({
          agent_id: match[1],
          display_name: match[2],
          start,
          end,
          in_leading_prefix: leading,
        });
        if (leading) prefixEnd = end;
      }
    }
    fence = nextFence;
    offset += line.length + 1;
  }
  return mentions;
}

export function messageTask(content: string, mentions = scanMentions(content)) {
  let task = content;
  for (const mention of mentions.slice().reverse())
    task = task.slice(0, mention.start) + task.slice(mention.end);
  return task.trim();
}

export function mentionCompletion(prefix: string) {
  let fence = "";
  for (const line of prefix.split("\n")) fence = updateFence(line, fence);
  if (fence) return null;
  const match = /(?:^|[^\w@])@([^@{}\s]*)$/u.exec(prefix);
  return match ? match[1] : null;
}

export function displayMentions(content: string): string {
  let result = content;
  for (const mention of scanMentions(content).reverse()) {
    const label = mention.display_name.replace(
      /[^\p{Letter}\p{Number}\s]/gu,
      "\\$&",
    );
    result =
      result.slice(0, mention.start) + "@" + label + result.slice(mention.end);
  }
  return result;
}

export function remapMemberIDs(content: string, members: RoomAgent[]): string {
  let result = content;
  for (const mention of scanMentions(content).reverse()) {
    const member = members.find(
      (candidate) => candidate.agent_type === mention.agent_id,
    );
    if (!member) throw new Error("首条消息中提及的成员不可用");
    result =
      result.slice(0, mention.start) +
      encodeMention(member) +
      result.slice(mention.end);
  }
  return result;
}
