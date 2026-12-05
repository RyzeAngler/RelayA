import { useEffect, useRef, useState } from "react";
import { Terminal } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import { studioApi } from "../../../api/studioApi";
import { formatErrorMessage } from "../../../api/queries";
import { terminalSocketURL } from "../../../api/terminalSocket";

type Phase = "idle" | "opening" | "connected" | "closing" | "exited" | "error";
type TerminalState = { phase: Phase; message?: string };

function connectTerminal(
  socket: WebSocket,
  terminal: Terminal,
  report: (value: TerminalState) => void,
) {
  let reported = false;
  socket.binaryType = "arraybuffer";
  const resize = () => {
    if (socket.readyState === WebSocket.OPEN)
      socket.send(
        JSON.stringify({
          type: "resize",
          rows: terminal.rows,
          cols: terminal.cols,
        }),
      );
  };
  const input = terminal.onData((value) => {
    if (socket.readyState === WebSocket.OPEN)
      socket.send(new TextEncoder().encode(value));
  });
  const dimensions = terminal.onResize(resize);
  socket.onopen = () => {
    report({ phase: "connected" });
    resize();
  };
  socket.onmessage = ({ data }: MessageEvent<unknown>) => {
    if (data instanceof ArrayBuffer) {
      terminal.write(new Uint8Array(data));
      return;
    }
    if (typeof data !== "string") return;
    try {
      const event: unknown = JSON.parse(data);
      if (event && typeof event === "object" && "type" in event) {
        if (
          event.type === "error" &&
          "message" in event &&
          typeof event.message === "string"
        ) {
          reported = true;
          report({ phase: "error", message: event.message });
        } else if (
          !reported &&
          event.type === "exited" &&
          "exit_code" in event &&
          typeof event.exit_code === "number"
        ) {
          reported = true;
          report({
            phase: "exited",
            message: `运行进程已退出（${event.exit_code}）`,
          });
        }
      }
    } catch {
      reported = true;
      report({ phase: "error", message: "运行窗口收到了无效消息" });
      socket.close();
    }
  };
  socket.onerror = () => {
    if (!reported) {
      reported = true;
      report({ phase: "error", message: "运行窗口连接失败" });
    }
  };
  socket.onclose = () => {
    input.dispose();
    dimensions.dispose();
    if (!reported) report({ phase: "error", message: "运行窗口连接已断开" });
  };
}

export function useTerminalPane(agentID: string) {
  const host = useRef<HTMLDivElement>(null);
  const [state, setState] = useState<TerminalState>({ phase: "opening" });
  useEffect(() => {
    const container = host.current;
    if (!container) return;
    let disposed = false;
    let socket: WebSocket | undefined;
    let terminalID: string | undefined;
    const terminalStyles = getComputedStyle(container);
    const terminalTheme = () => ({
      background: terminalStyles.getPropertyValue("--term-bg").trim(),
      foreground: terminalStyles.getPropertyValue("--term-text").trim(),
    });
    const terminal = new Terminal({
      cursorBlink: false,
      fontSize: 12,
      fontFamily: terminalStyles.getPropertyValue("--font-mono").trim(),
      theme: terminalTheme(),
    });
    const themeObserver = new MutationObserver(() => {
      terminal.options.theme = terminalTheme();
    });
    themeObserver.observe(document.documentElement, {
      attributeFilter: ["data-theme"],
    });
    const fit = new FitAddon();
    terminal.loadAddon(fit);
    terminal.open(container);
    const observer = new ResizeObserver(() => {
      if (container.clientWidth && container.clientHeight) fit.fit();
    });
    observer.observe(container);
    const attach = async () => {
      try {
        const opened = await studioApi.openTerminal(agentID);
        terminalID = opened.terminal_id;
        const url = await terminalSocketURL(opened);
        if (disposed) {
          terminalID = undefined;
          await studioApi.detachTerminal(opened.terminal_id);
          return;
        }
        socket = new WebSocket(url);
        connectTerminal(socket, terminal, (value) => {
          if (!disposed) setState(value);
        });
      } catch (error) {
        let message = formatErrorMessage(error);
        if (terminalID && !socket) {
          try {
            await studioApi.detachTerminal(terminalID);
          } catch (cleanup) {
            message += " · " + formatErrorMessage(cleanup);
          }
        }
        if (!disposed) setState({ phase: "error", message });
        else console.warn("运行窗口连接已关闭", message);
      }
    };
    // React Strict Mode mounts twice; only the surviving view requests a PTY.
    const start = window.setTimeout(() => void attach(), 0);
    return () => {
      disposed = true;
      window.clearTimeout(start);
      observer.disconnect();
      themeObserver.disconnect();
      socket?.close();
      terminal.dispose();
      // A connected WebSocket owns its viewer; closing it leaves the turn alive.
    };
  }, [agentID]);
  return { host, state };
}
