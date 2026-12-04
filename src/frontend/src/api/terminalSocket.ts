import type { TerminalOpened } from "../types/studio";
import { getServiceConnection } from "./serviceClients";

export async function terminalSocketURL(opened: TerminalOpened): Promise<URL> {
  const { apiBase } = await getServiceConnection("studio");
  const base = new URL(apiBase, window.location.href);
  const socket = new URL(opened.ws_path, base);
  const path = `/api/studio/v1/terminals/${encodeURIComponent(opened.terminal_id)}/ws`;
  if (
    !["http:", "https:"].includes(base.protocol) ||
    !["127.0.0.1", "localhost", "[::1]"].includes(base.hostname) ||
    socket.origin !== base.origin ||
    socket.pathname !== path ||
    socket.hash ||
    socket.username ||
    socket.password ||
    socket.searchParams.size !== 1 ||
    !socket.searchParams.get("ticket")
  )
    throw new Error("运行窗口连接地址无效");
  socket.protocol = base.protocol === "https:" ? "wss:" : "ws:";
  return socket;
}
