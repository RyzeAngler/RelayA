import raw from "../../scripts/fixtures.json";
import type { LocalNode, SettingsData, TaskDetail } from "../types/api";

export function fixtures() {
  return structuredClone(raw) as unknown as {
    node: LocalNode;
    settings: SettingsData;
    tasks: TaskDetail[];
  };
}
