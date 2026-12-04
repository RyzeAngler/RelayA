import raw from "../../../src/frontend/scripts/fixtures.json";
import type {
  LocalNode,
  SettingsData,
  TaskDetail,
  TaskSummary,
} from "../../../src/frontend/src/types/api";

export function fixtures() {
  return structuredClone(raw) as unknown as {
    node: LocalNode;
    settings: SettingsData;
    tasks: (TaskSummary & TaskDetail)[];
  };
}
