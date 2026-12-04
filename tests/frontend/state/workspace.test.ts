import { beforeEach, describe, expect, it } from "vitest";
import { useWorkspace } from "../../../src/frontend/src/state/workspace";

beforeEach(() => useWorkspace.setState(useWorkspace.getInitialState(), true));
describe("workspace state", () => {
  it("preserves per-task execution drafts across navigation and partial updates", () => {
    const state = useWorkspace.getState();
    state.setDraft("a", { directory: "/work/a", agentId: "codex" });
    state.setDraft("b", { directory: "/work/b", agentId: "claude" });
    state.openTask("b");
    state.setDraft("a", { agentId: "claude" });
    state.navigate("settings");
    state.openTask("a");
    expect(useWorkspace.getState().drafts).toEqual({
      a: { directory: "/work/a", agentId: "claude" },
      b: { directory: "/work/b", agentId: "claude" },
    });
  });
  it("reveals a task opened from the network outside current filters", () => {
    const state = useWorkspace.getState();
    state.setTaskView({
      filter: "completed",
      scope: "sent",
      search: "unrelated",
      taskPage: 4,
    });
    useWorkspace.getState().openTask("incoming");
    expect(useWorkspace.getState()).toMatchObject({
      page: "tasks",
      expandedTask: "incoming",
      revealTask: "incoming",
      filter: "all",
      scope: "all",
      search: "",
      taskPage: 1,
    });
  });
});
