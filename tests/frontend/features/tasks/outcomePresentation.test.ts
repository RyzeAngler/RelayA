import { describe, expect, it } from "vitest";
import { getOutcomePresentation } from "../../../../src/frontend/src/features/tasks/outcomePresentation";

describe("getOutcomePresentation", () => {
  it("preserves an explicit provider failure", () => {
    expect(
      getOutcomePresentation({
        status: "failed",
        failure: { code: "PROVIDER_FAILED", message: "denied" },
      }),
    ).toEqual({
      kind: "failure",
      heading: "PROVIDER_FAILED",
      message: "denied",
    });
  });

  it("renders a non-empty summary without surrounding whitespace", () => {
    expect(
      getOutcomePresentation({ status: "completed", summary: "  done  " }),
    ).toEqual({ kind: "summary", heading: "done" });
  });

  it("does not turn a missing summary into a success message", () => {
    expect(getOutcomePresentation({ status: "completed" })).toEqual({
      kind: "empty",
      heading: "暂无文本摘要",
      message: "当前结果没有可展示的文本摘要。",
    });
  });
});
