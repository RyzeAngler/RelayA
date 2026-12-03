import { afterEach, describe, expect, it, vi } from "vitest";
import { subscribeEventStream } from "../../../src/frontend/src/api/eventStream";
import type { ServicesState } from "../../../src/frontend/src/lib/desktopBridge";

function fixture() {
  let state: ServicesState = {
    hub: {
      status: "ready",
      baseUrl: "http://127.0.0.1:41001",
      apiToken: "old-token",
      diagnostics: "",
    },
    studio: {
      status: "ready",
      baseUrl: "http://127.0.0.1:41002",
      apiToken: "studio-token",
      diagnostics: "",
    },
  };
  let emit!: (state: ServicesState) => void;
  const unsubscribe = vi.fn();
  const services = {
    getState: async () => state,
    onStateChange: (listener: typeof emit) => {
      emit = listener;
      return unsubscribe;
    },
  };
  vi.stubGlobal("window", { suxuanDesktop: { services } });
  const streams: {
    controller: ReadableStreamDefaultController<Uint8Array>;
    cancel: ReturnType<typeof vi.fn>;
  }[] = [];
  const fetchMock = vi.fn().mockImplementation(async () => {
    const cancel = vi.fn();
    const stream = new ReadableStream<Uint8Array>({
      start(controller) {
        streams.push({ controller, cancel });
      },
      cancel,
    });
    return { ok: true, body: stream };
  });
  vi.stubGlobal("fetch", fetchMock);
  return {
    streams,
    fetchMock,
    unsubscribe,
    update(hub: Partial<ServicesState["hub"]>) {
      state = { ...state, hub: { ...state.hub, ...hub } };
      emit(state);
    },
    frame(index: number, id: string) {
      streams[index].controller.enqueue(
        new TextEncoder().encode(
          `id: ${id}\ndata: ${JSON.stringify({ code: 0, data: { type: "task.updated", id } })}\n\n`,
        ),
      );
    },
  };
}

afterEach(() => vi.useRealTimers());

describe("service-aware event stream", () => {
  it("discards a late response and its queued events from an obsolete Hub connection", async () => {
    const f = fixture();
    let resolveOld!: (value: unknown) => void;
    f.fetchMock.mockImplementationOnce(
      () => new Promise((resolve) => (resolveOld = resolve)),
    );
    const onEvent = vi.fn();
    const onConnect = vi.fn();
    const stop = subscribeEventStream(onEvent, vi.fn(), onConnect);
    try {
      await vi.waitFor(() => expect(f.fetchMock).toHaveBeenCalledOnce());
      f.update({
        baseUrl: "http://127.0.0.1:42001",
        apiToken: "new-token",
      });
      await vi.waitFor(() => expect(onConnect).toHaveBeenCalledOnce());
      f.frame(0, "new-event");
      await vi.waitFor(() => expect(onEvent).toHaveBeenCalledOnce());
      const cancelOld = vi.fn();
      const oldBody = new ReadableStream({
        start(controller) {
          controller.enqueue(
            new TextEncoder().encode(
              'data: {"code":0,"data":{"type":"task.updated","id":"stale-event"}}\n\n',
            ),
          );
        },
        cancel: cancelOld,
      });
      resolveOld({ ok: true, body: oldBody });
      await vi.waitFor(() => expect(cancelOld).toHaveBeenCalledOnce());
      expect(onConnect).toHaveBeenCalledOnce();
      expect(onEvent).toHaveBeenCalledExactlyOnceWith({
        type: "task.updated",
        id: "new-event",
      });
    } finally {
      stop();
    }
  });

  it("aborts a failed Hub stream and reconnects with a fresh origin, token and cursor", async () => {
    const f = fixture();
    const onEvent = vi.fn();
    const onError = vi.fn();
    const onConnect = vi.fn();
    const stop = subscribeEventStream(onEvent, onError, onConnect);
    try {
      await vi.waitFor(() => expect(onConnect).toHaveBeenCalledOnce());
      f.frame(0, "old-event");
      await vi.waitFor(() => expect(onEvent).toHaveBeenCalledOnce());
      const oldSignal = f.fetchMock.mock.calls[0][1].signal as AbortSignal;

      f.update({ status: "failed", diagnostics: "Hub exited" });
      expect(oldSignal.aborted).toBe(true);
      expect(onError).toHaveBeenCalledOnce();
      await vi.waitFor(() =>
        expect(f.streams[0].cancel).toHaveBeenCalledOnce(),
      );
      expect(f.fetchMock).toHaveBeenCalledOnce();

      f.update({
        status: "ready",
        baseUrl: "http://127.0.0.1:42001",
        apiToken: "new-token",
        diagnostics: "",
      });
      await vi.waitFor(() => expect(onConnect).toHaveBeenCalledTimes(2));
      expect(f.fetchMock.mock.calls[1][0]).toBe(
        "http://127.0.0.1:42001/api/v1/events/stream?types=task.*,peer.*,agent.*,settings.*",
      );
      const headers = new Headers(f.fetchMock.mock.calls[1][1].headers);
      expect(headers.get("Authorization")).toBe("Bearer new-token");
      expect(headers.has("Last-Event-ID")).toBe(false);
      f.frame(1, "new-event");
      await vi.waitFor(() =>
        expect(onEvent).toHaveBeenLastCalledWith({
          type: "task.updated",
          id: "new-event",
        }),
      );
    } finally {
      stop();
    }
    expect(f.unsubscribe).toHaveBeenCalledOnce();
    expect((f.fetchMock.mock.calls[1][1].signal as AbortSignal).aborted).toBe(
      true,
    );
  });

  it("cancels a scheduled reconnect and ignores state updates after unsubscribe", async () => {
    vi.useFakeTimers();
    const f = fixture();
    const stop = subscribeEventStream(vi.fn());
    await vi.waitFor(() => expect(f.fetchMock).toHaveBeenCalledOnce());
    f.streams[0].controller.close();
    await vi.advanceTimersByTimeAsync(1);
    stop();
    f.update({ status: "ready", apiToken: "later-token" });
    await vi.advanceTimersByTimeAsync(5000);
    expect(f.fetchMock).toHaveBeenCalledOnce();
    expect(f.unsubscribe).toHaveBeenCalledOnce();
  });
});
