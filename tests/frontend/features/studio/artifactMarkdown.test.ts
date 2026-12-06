import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { expect, it } from "vitest";
import { MessageContent } from "../../../../src/frontend/src/features/studio/MessageContent";

it("renders delivered Markdown headings and GFM tables", () => {
  const report = [
    "## 核验清单",
    "",
    "| 文件 | 结果 |",
    "| --- | --- |",
    "| `one.ts` | 已读 |",
    "| `two.ts` | 待核对 |",
  ].join("\n");
  const root = document.createElement("div");
  root.innerHTML = renderToStaticMarkup(
    createElement(MessageContent, { content: report }),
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
});
