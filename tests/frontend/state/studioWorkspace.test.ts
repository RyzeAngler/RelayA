import { expect, it } from "vitest";
import { useStudioWorkspace } from "../../../src/frontend/src/state/studioWorkspace";

it("opens room creation with or without a project and restores the selected room draft", () => {
  const state = useStudioWorkspace.getState;
  state().selectRoom("old");
  state().setDraft("current-session", "在用的草稿");
  state().startRoom();
  expect(state().roomCreation).toEqual({ projectID: undefined });
  state().startRoom("selected-project");
  expect(state().roomCreation).toEqual({ projectID: "selected-project" });
  state().selectRoom("old");
  expect(state().roomCreation).toBeNull();
  expect(state().drafts["current-session"]).toBe("在用的草稿");
});
