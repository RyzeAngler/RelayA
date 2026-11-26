import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient } from "@tanstack/react-query";
import {
  desktopApi,
  DesktopApiError,
} from "../../../src/frontend/src/api/desktopApi";
import {
  formatErrorMessage,
  mergeTasks,
  queries,
} from "../../../src/frontend/src/api/queries";
import { fixtures } from "../fixtures/fixtures";

afterEach(() => vi.restoreAllMocks());
describe("task query cache", () => {
  it("keeps the latest revision when inbox and sent contain the same task", () => {
    const [task, second] = fixtures().tasks;
    const updated = { ...task, revision: 5, status: "running" as const };
    expect(mergeTasks([updated, second], [task])).toEqual([updated, second]);
    expect(mergeTasks([], [])).toEqual([]);
  });
  it("reads every mailbox page before merging results", async () => {
    const { tasks } = fixtures();
    const request = vi
      .spyOn(desktopApi, "listTasks")
      .mockImplementation(async (mailbox, page = 1) => ({
        items: mailbox === "inbox" ? [tasks[page === 1 ? 0 : 2]] : [tasks[1]],
        pagination: {
          page,
          page_size: 1,
          total: mailbox === "inbox" ? 2 : 1,
          total_pages: mailbox === "inbox" ? 2 : 1,
          has_previous: page > 1,
          has_next: mailbox === "inbox" && page === 1,
        },
      }));
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    const result = await client.fetchQuery(queries.tasks());
    expect(result.map((task) => task.task_id)).toEqual([
      "RA-042",
      "RA-043",
      "RA-044",
    ]);
    expect(request).toHaveBeenCalledWith(
      "inbox",
      2,
      100,
      expect.any(AbortSignal),
    );
    client.clear();
  });
  it("does not silently publish a partial mailbox when one request fails", async () => {
    vi.spyOn(desktopApi, "listTasks").mockRejectedValue(
      new Error("unavailable"),
    );
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    await expect(client.fetchQuery(queries.tasks())).rejects.toThrow(
      "unavailable",
    );
    expect(client.getQueryData(["tasks"])).toBeUndefined();
    client.clear();
  });
  it("distinguishes a revision conflict from connectivity failure", () => {
    expect(formatErrorMessage(new DesktopApiError("conflict", 409, 409))).toBe(
      "数据已更新，请刷新后重试",
    );
    expect(formatErrorMessage(new TypeError("Failed to fetch"))).toBe(
      "无法连接 RelayA，请检查本机服务",
    );
  });
});
