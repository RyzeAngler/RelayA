import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { expect, it } from "vitest";
import { MessageContent } from "../../../../src/frontend/src/features/studio/MessageContent";
import { splitArtifactDocument } from "../../../../src/frontend/src/features/studio/planArtifacts";

it("renders delivered Markdown headings and GFM table rows without interpreting echoed receipt fields as headings", () => {
  const receipt = [
    "session_id: session-test",
    "plan_seq: 1",
    "node_id: review",
    "agent: instance",
    "role: verifier",
    "verdict: pass",
  ].join("\n");
  const report = [
    "## 核验清单",
    "",
    "| 文件 | 结果 |",
    "| --- | --- |",
    "| `one.ts` | 已读 |",
    "| `two.ts` | 待核对 |",
  ].join("\n");
  const source = `---\n${receipt}\n---\n\n正在读取。---\n${receipt.replace("agent: instance", "agent: 核验员")}\n---\n\n${report}`;
  const { body, metadata } = splitArtifactDocument(source);
  const root = document.createElement("div");
  root.innerHTML = renderToStaticMarkup(
    createElement(MessageContent, { content: body }),
  );
  expect(root.querySelector("h2")?.textContent).toBe("核验清单");
  expect(root.querySelectorAll("h2")).toHaveLength(1);
  expect(
    root.querySelectorAll(".markdown-table-scroll table thead th"),
  ).toHaveLength(2);
  expect(
    [...root.querySelectorAll("tbody tr td:first-child code")].map(
      (n) => n.textContent,
    ),
  ).toEqual(["one.ts", "two.ts"]);
  expect(metadata).toContain("正在读取。");
  const different = source.replace(
    "正在读取。---\nsession_id: session-test",
    "正在读取。---\nsession_id: different",
  );
  expect(splitArtifactDocument(different).body).toContain(
    "session_id: different",
  );
});
