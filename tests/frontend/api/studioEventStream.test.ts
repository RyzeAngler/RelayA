import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  studioInvalidationKeys,
  subscribeStudioEvents,
} from "../../../src/frontend/src/api/studioEventStream";
import type { ServicesState } from "../../../src/frontend/src/lib/desktopBridge";
import type { StudioEvent } from "../../../src/frontend/src/types/studio";

import { mergeRoomMessages } from "../../../src/frontend/src/api/roomMessageSnapshots";
import { roomMessage } from "../fixtures/studioFixtures";

it("recovers missed messages from a pending REST read without rolling back a live turn", () => {
  const row = { ...roomMessage(), status: "streaming" as const };
  const missed = { ...roomMessage(), id: "missed", seq: 1 };
  const cached = { messages: [row] };
  const older = { ...row, trace_steps: [], content_markdown: "" };
  const restored = mergeRoomMessages(cached, { messages: [missed, older] });
  expect(restored.messages).toEqual([missed, row]);
  const final = { ...row, status: "completed" as const, seq: 3 };
  const finished = mergeRoomMessages(restored, { messages: [final] });
  expect(mergeRoomMessages(finished, { messages: [row] })).toBe(finished);
});

describe("studioInvalidationKeys", () => {
  it("refreshes the room title in the sidebar and header after a user submission", () => {
    for (const type of ["run.created", "message.created"]) {
      const keys = studioInvalidationKeys({
        type,
        project_id: "p1",
        room_id: "r1",
        message: { ...roomMessage(), room_id: "r1", sender_kind: "user" },
      });
      expect(keys).toContainEqual(["studio", "rooms", "p1"]);
      expect(keys).toContainEqual(["studio", "room", "r1"]);
    }
  });
  it("refreshes derived room member activity when only a turn update arrives", () => {
    expect(
      studioInvalidationKeys({ type: "turn.updated", room_id: "room-42" }),
    ).toEqual([
      ["studio", "room", "room-42"],
      ["studio", "runs", "room-42"],
      ["studio", "messages", "room-42"],
    ]);
  });
  it("scopes streaming events strictly to the target room messages and never invalidates catalog or discovered", () => {
    const keys = studioInvalidationKeys({
      type: "stream.event",
      room_id: "room-42",
    });
    expect(keys).toEqual([["studio", "messages", "room-42"]]);
    for (const event of [
      { type: "stream.event", room_id: "r1" },
      { type: "message.created", room_id: "r1" },
      { type: "message.updated", room_id: "r1" },
      { type: "agent.updated", room_id: "r1" },
      { type: "background_service.updated" },
      { type: "stream_reset" },
    ]) {
      const result = studioInvalidationKeys(event);
      expect(result).not.toContainEqual(["studio", "catalog"]);
      expect(result).not.toContainEqual(["studio", "discovered"]);
      expect(result).not.toContainEqual(["studio", "git-diff"]);
    }
  });

  it("targets services and consensus by scope", () => {
    expect(
      studioInvalidationKeys({ type: "background_service.updated" }),
    ).toEqual([["studio", "services"]]);
    expect(
      studioInvalidationKeys({
        type: "consensus.updated",
        project_id: "proj-1",
      }),
    ).toEqual([["studio", "consensus", "proj-1"]]);
  });
});

describe("subscribeStudioEvents", () => {
  const fetchMock = vi.fn();
  let emitState: ((state: ServicesState) => void) | undefined;

  const readyState = (token: string): ServicesState => ({
    hub: {
      status: "failed",
      baseUrl: "",
      apiToken: "",
      diagnostics: "Hub down",
    },
    studio: {
      status: "ready",
      baseUrl: "http://127.0.0.1:44002",
      apiToken: token,
      diagnostics: "",
    },
  });

  beforeEach(() => {
    emitState = undefined;
    vi.stubGlobal("window", {
      suxuanDesktop: {
        services: {
          getState: async () => readyState("studio-token-1"),
          onStateChange: (listener: (state: ServicesState) => void) => {
            emitState = listener;
            return () => {
              emitState = undefined;
            };
          },
        },
      },
    });
    vi.stubGlobal("fetch", fetchMock);
    fetchMock.mockReset();
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("streams Studio SSE frames and rotates cleanly when Studio credentials change", async () => {
    const encoder = new TextEncoder();
    const controllers: ReadableStreamDefaultController<Uint8Array>[] = [];
    fetchMock.mockImplementation(
      (_url: string, init?: RequestInit) =>
        new Promise((resolve) => {
          const stream = new ReadableStream<Uint8Array>({
            start(controller) {
              controllers.push(controller);
              init?.signal?.addEventListener("abort", () => {
                try {
                  controller.close();
                } catch {
                  // already closed
                }
              });
            },
          });
          resolve({ ok: true, status: 200, body: stream });
        }),
    );

    const received: StudioEvent[] = [];
    const connectionStates: boolean[] = [];
    const stop = subscribeStudioEvents(
      (event) => received.push(event),
      (live) => connectionStates.push(live),
    );

    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
    expect(fetchMock.mock.calls[0][0]).toBe(
      "http://127.0.0.1:44002/api/studio/v1/events",
    );
    expect(
      new Headers(fetchMock.mock.calls[0][1].headers).get("Authorization"),
    ).toBe("Bearer studio-token-1");

    controllers[0].enqueue(
      encoder.encode(
        'id: 1\nevent: stream.event\ndata: {"type":"stream.event","room_id":"r1"}\n\n',
      ),
    );
    await vi.waitFor(() =>
      expect(received).toEqual([{ type: "stream.event", room_id: "r1" }]),
    );
    expect(connectionStates.at(-1)).toBe(true);

    emitState?.(readyState("studio-token-2"));
    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2));
    expect(
      new Headers(fetchMock.mock.calls[1][1].headers).get("Authorization"),
    ).toBe("Bearer studio-token-2");

    stop();
  });
});
