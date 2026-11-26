const assert = require("node:assert/strict");
const test = require("node:test");
const { compactDiagnostics } = require("../../desktop/hub-process.cjs");

test("compactDiagnostics keeps the last three non-empty trimmed lines within the 4000-char bound", () => {
  const input = "\n  line1  \n\nline2\r\nline3\n  line4 \n";
  assert.equal(compactDiagnostics(input), "line2\nline3\nline4");
  assert.equal(compactDiagnostics(""), "");
  const huge = "a".repeat(5000);
  assert.equal(compactDiagnostics(huge).length, 4000);
});
