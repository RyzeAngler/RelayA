export const SSE_RECONNECT_DELAY_MS = 1500;

export interface ParsedSseBlock {
  eventId?: string;
  event?: string;
  data: string;
}

export function parseSseBlock(block: string): ParsedSseBlock {
  const fields = new Map<string, string>();
  const dataLines: string[] = [];
  block.split("\n").forEach((line) => {
    if (line.startsWith(":")) return;
    const colon = line.indexOf(":");
    if (colon < 0) return;
    const name = line.slice(0, colon);
    const value = line.slice(colon + 1).replace(/^ /, "");
    if (name === "data") dataLines.push(value);
    else fields.set(name, value);
  });
  return {
    eventId: fields.get("id"),
    event: fields.get("event"),
    data: dataLines.join("\n"),
  };
}

export async function readSseFrames(
  stream: ReadableStream<Uint8Array>,
  signal: AbortSignal,
  onBlock: (block: ParsedSseBlock) => void,
  label: string,
): Promise<void> {
  const reader = stream.getReader();
  const abort = () => {
    void reader.cancel().catch((error: unknown) => {
      console.error(`${label} cancellation failed`, error);
    });
  };
  signal.addEventListener("abort", abort, { once: true });
  const decoder = new TextDecoder();
  let buffer = "";
  try {
    while (!signal.aborted) {
      const { value, done } = await reader.read();
      if (done || signal.aborted) break;
      buffer = (buffer + decoder.decode(value, { stream: true })).replaceAll(
        "\r\n",
        "\n",
      );
      let boundary = buffer.indexOf("\n\n");
      while (boundary >= 0 && !signal.aborted) {
        onBlock(parseSseBlock(buffer.slice(0, boundary)));
        buffer = buffer.slice(boundary + 2);
        boundary = buffer.indexOf("\n\n");
      }
    }
  } finally {
    signal.removeEventListener("abort", abort);
    await reader.cancel().catch(() => {});
    reader.releaseLock();
  }
}

export function waitForSseRetry(
  signal: AbortSignal,
  delayMs = SSE_RECONNECT_DELAY_MS,
): Promise<void> {
  return new Promise((resolve) => {
    const finish = () => {
      clearTimeout(timer);
      signal.removeEventListener("abort", finish);
      resolve();
    };
    const timer = setTimeout(finish, delayMs);
    signal.addEventListener("abort", finish, { once: true });
    if (signal.aborted) finish();
  });
}
