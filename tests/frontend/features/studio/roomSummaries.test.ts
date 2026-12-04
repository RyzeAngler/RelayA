import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { expect, it, vi } from "vitest";
import { ProjectSidebar } from "../../../../src/frontend/src/features/studio/ProjectSidebar";
import { studioApi } from "../../../../src/frontend/src/api/studioApi";
import { studioQueries } from "../../../../src/frontend/src/api/studioQueries";
import type {
  StudioProject,
  StudioRoomSummary,
} from "../../../../src/frontend/src/types/studio";

it("shows repeated member types and empty rooms without fetching room details", async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  const client = new QueryClient({
    defaultOptions: { queries: { staleTime: Infinity } },
  });
  const project: StudioProject = {
    id: "p",
    name: "Project",
    root_path: "/work",
    is_git_repo: false,
    git_branch: "",
    budget_limit_usd: 0,
    created_at: "",
    updated_at: "",
  };
  const populated: StudioRoomSummary = {
    id: "one",
    project_id: project.id,
    title: "One",
    active_session_id: "s",
    next_seq: 1,
    max_handoff_hops: 2,
    always_use_host: false,
    host_agent_id: "",
    created_at: "",
    updated_at: "",
    member_agent_types: ["codex", "claude", "codex"],
  };
  client.setQueryData(studioQueries.rooms(project.id).queryKey, {
    rooms: [populated, { ...populated, id: "two", member_agent_types: [] }],
  });
  const readRoom = vi.spyOn(studioApi, "room");
  const host = document.createElement("div");
  const root = createRoot(host);
  const select = vi.fn();
  try {
    await act(async () =>
      root.render(
        createElement(
          QueryClientProvider,
          { client },
          createElement(ProjectSidebar, {
            projects: [project],
            onSelect: select,
          }),
        ),
      ),
    );
    const rooms = host.querySelectorAll<HTMLButtonElement>("[data-room]");
    expect(rooms).toHaveLength(2);
    expect(
      [...rooms[0].querySelectorAll("svg")].map((icon) => icon.dataset.brand),
    ).toEqual(["codex", "claude", "codex"]);
    expect(rooms[1].querySelectorAll("svg")).toHaveLength(0);
    await act(async () => rooms[1].click());
    expect(select).toHaveBeenCalledWith("p", "two");
    expect(readRoom).not.toHaveBeenCalled();
  } finally {
    await act(async () => root.unmount());
    client.clear();
  }
});
