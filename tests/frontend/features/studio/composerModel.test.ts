import { describe, expect, it } from "vitest";
import {
  encodeMention,
  mentionCompletion,
  messageTask,
  remapMemberIDs,
  scanMentions,
} from "../../../../src/frontend/src/features/studio/composerModel";
import { roomAgent } from "../../fixtures/studioFixtures";
const codex = roomAgent();
const peer = { ...roomAgent("antigravity"), display_name: codex.display_name };
const first = encodeMention(codex);
const second = encodeMention(peer);
describe("structured room mentions", () => {
  it("uses stable IDs for namesakes, including after emoji, and distinguishes inline mentions", () => {
    const text = first + " " + second + " 🔎请交给 " + first;
    const mentions = scanMentions(text);
    expect(
      mentions.map((m) => [
        m.agent_id,
        m.in_leading_prefix,
        text.slice(m.start, m.end),
      ]),
    ).toEqual([
      [codex.id, true, first],
      [peer.id, true, second],
      [codex.id, false, first],
    ]);
    expect(messageTask(text)).toBe("🔎请交给");
  });
  it("keeps email, decorators, literal names and fenced examples out of routing", () => {
    expect(
      scanMentions(
        "user@Codex.com\n@Override\n@Codex\n~~~~ts\n" +
          first +
          "\n~~~\n" +
          second +
          "\n~~~~\n🔎" +
          second,
      ),
    ).toEqual([
      expect.objectContaining({ agent_id: peer.id, in_leading_prefix: false }),
    ]);
    expect(
      scanMentions("~~~\r\n" + first + "\r\n~~~\r\n" + second).map(
        (token) => token.agent_id,
      ),
    ).toEqual([peer.id]);
    expect(mentionCompletion("请交给@Co")).toBe("Co");
    expect(mentionCompletion("user@Co")).toBeNull();
    expect(mentionCompletion("```\n@Cod")).toBeNull();
  });
  it("maps temporary new-room selections to assigned member IDs", () => {
    expect(remapMemberIDs("@{codex:Codex} 说明", [codex])).toBe(
      first + " 说明",
    );
    expect(() => remapMemberIDs("@{claude:Claude} 说明", [codex])).toThrow();
  });
});
