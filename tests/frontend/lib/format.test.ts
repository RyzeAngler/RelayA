import { describe, expect, it } from "vitest";
import {
  formatFileAvailability,
  formatFileSize,
  formatShortId,
  getTaskTone,
  isTaskTerminal,
} from "../../../src/frontend/src/lib/format";

describe("format utilities", () => {
  it("maps backend artifact availability enum values accurately", () => {
    expect(formatFileAvailability("ready")).toBe("可下载");
    expect(formatFileAvailability("receiving")).toBe("传输中");
    expect(formatFileAvailability("failed")).toBe("传输失败");
    expect(formatFileAvailability("missing")).toBe("文件缺失");
  });

  it("formats file sizes and identifiers consistently", () => {
    expect(formatFileSize(512)).toBe("512 B");
    expect(formatFileSize(2048)).toBe("2 KB");
    expect(formatFileSize(1.5 * 1024 * 1024)).toBe("1.5 MB");
    expect(formatShortId("short-id")).toBe("short-id");
    expect(formatShortId("1234567890abcdef12345")).toBe("123456789…12345");
  });

  it("classifies terminal task states and status tones", () => {
    expect(isTaskTerminal("completed")).toBe(true);
    expect(isTaskTerminal("failed")).toBe(true);
    expect(isTaskTerminal("running")).toBe(false);
    expect(getTaskTone("completed")).toBe("green");
    expect(getTaskTone("failed")).toBe("red");
    expect(getTaskTone("pending_acceptance")).toBe("amber");
    expect(getTaskTone("running")).toBe("violet");
    expect(getTaskTone("cancelled")).toBe("neutral");
  });
});
