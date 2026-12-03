import { describe, expect, it } from "vitest";
import {
  addressCompletion,
  chatDraft,
} from "../../../../src/frontend/src/features/studio/composerModel";
import { roomAgent } from "../../fixtures/studioFixtures";
const agents = [
  roomAgent(),
  roomAgent("antigravity"),
  roomAgent("deepseek-harness"),
];
describe("chat routing prefix", () => {
  it("separates multiple recipients, including a name containing spaces, from the Markdown body", () => {
    expect(chatDraft("@Codex @DeepSeek Harness 现在几点了？", agents)).toEqual({
      content_markdown: "现在几点了？",
      mention_all: false,
      agent_ids: ["agent-codex", "agent-deepseek-harness"],
      no_file_edit_requested: false,
    });
    expect(chatDraft("@全部 协作", agents)).toMatchObject({
      content_markdown: "协作",
      mention_all: true,
      agent_ids: [],
    });
  });
  it.each([
    "请联系 @Codex 一起看",
    "user@Codex.com",
    "@CodexExtra 文件",
    "@Codex_dev 分析",
    "@Codex2 分析",
    "@Codex.com",
    "    @Codex 是一行代码",
    "\n@Codex 保留换行",
    "> @Codex 引用",
    "\`@Codex\`",
    "\`\`\`\n@Codex\n\`\`\`",
    "一段话\n@全部 下一段",
  ])(
    "broadcasts unaddressed literal text without changing it: %s",
    (content) => {
      expect(chatDraft(content, agents)).toMatchObject({
        content_markdown: content,
        agent_ids: [],
        mention_all: true,
      });
    },
  );
  it("retains the exact body whitespace beyond the address separator", () => {
    expect(
      chatDraft("@Codex\r\n    const n = 1;\n", agents).content_markdown,
    ).toBe("    const n = 1;\n");
    expect(chatDraft("@Codex", agents).content_markdown).toBe("");
    expect(chatDraft("@", agents).content_markdown).toBe("");
    expect(chatDraft("@Codex @ ", agents).content_markdown).toBe("");
    expect(chatDraft("@Codex\n@Antigravity 是示例", agents)).toMatchObject({
      content_markdown: "@Antigravity 是示例",
      agent_ids: ["agent-codex"],
    });
  });
  it("accepts a Han character immediately after any matched recipient and leaves later mentions in the body", () => {
    expect(
      chatDraft("@codex分析当前项目，联系 @Antigravity。", agents),
    ).toMatchObject({
      content_markdown: "分析当前项目，联系 @Antigravity。",
      agent_ids: ["agent-codex"],
      mention_all: false,
    });
    expect(
      chatDraft("@Codex   @Antigravity审阅 @Codex 的建议", agents),
    ).toMatchObject({
      content_markdown: "审阅 @Codex 的建议",
      agent_ids: ["agent-codex", "agent-antigravity"],
    });
    expect(chatDraft("@全部一起检查", agents)).toMatchObject({
      content_markdown: "一起检查",
      mention_all: true,
    });
  });
  it("offers completions only within the address prefix", () => {
    expect(addressCompletion("@Codex @De", 10, agents)).toMatchObject({
      query: "De",
      start: 7,
    });
    expect(addressCompletion("联系 @Co", 6, agents)).toBeNull();
    expect(addressCompletion("> @Co", 5, agents)).toBeNull();
    expect(addressCompletion("user@Co", 7, agents)).toBeNull();
    expect(addressCompletion("    @Co", 7, agents)).toBeNull();
    expect(addressCompletion("@Codex\n@Co", 10, agents)).toBeNull();
  });
});
