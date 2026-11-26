import type { TaskOutcome } from "../../types/api";

export type OutcomePresentation =
  | { kind: "failure"; heading: string; message: string }
  | { kind: "summary"; heading: string }
  | { kind: "empty"; heading: string; message: string };

export function getOutcomePresentation(
  outcome: TaskOutcome,
): OutcomePresentation {
  if (outcome.failure) {
    return {
      kind: "failure",
      heading: outcome.failure.code,
      message: outcome.failure.message,
    };
  }

  const summary = outcome.summary?.trim();
  if (summary) {
    return { kind: "summary", heading: summary };
  }

  return {
    kind: "empty",
    heading: "暂无文本摘要",
    message: "当前结果没有可展示的文本摘要。",
  };
}
