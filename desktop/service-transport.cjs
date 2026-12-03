const { spawn } = require("node:child_process");
const http = require("node:http");
const net = require("node:net");

function findFreePort() {
  return new Promise((resolve, reject) => {
    const server = net.createServer();
    server.once("error", reject);
    server.listen(0, "127.0.0.1", () => {
      const address = server.address();
      const port = typeof address === "object" && address ? address.port : 0;
      server.close((error) => (error ? reject(error) : resolve(port)));
    });
  });
}

function compactDiagnostics(value) {
  const lines = String(value || "")
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter(Boolean);
  return lines.slice(-3).join("\n").slice(-4000);
}

function waitForHealth(port, child, getDiagnostics, isQuitting, options = {}) {
  const { healthPath = "/api/v1/health", apiToken = "", signal, timeoutMs = 15000 } = options;
  return new Promise((resolve, reject) => {
    const deadline = Date.now() + timeoutMs;
    let timer;
    let request;
    let settled = false;
    const finish = (error) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      request?.destroy();
      child.removeListener("exit", onClose);
      child.removeListener("close", onClose);
      child.removeListener("error", onError);
      signal?.removeEventListener("abort", onAbort);
      if (error) reject(error);
      else resolve();
    };
    const onClose = (code, closeSignal) => {
      const reason = closeSignal ? `信号 ${closeSignal}` : `退出码 ${code ?? "未知"}`;
      const detail = compactDiagnostics(getDiagnostics());
      finish(new Error(`服务提前退出（${reason}）${detail ? `：${detail}` : ""}`));
    };
    const onError = (error) => finish(new Error(`服务启动失败：${error.message}`));
    const onAbort = () => finish(new Error("服务启动已取消"));
    const retry = (attempt) => {
      if (settled || timer || request !== attempt) return;
      request = undefined;
      attempt.destroy();
      timer = setTimeout(() => { timer = undefined; check(); }, 100);
    };
    const check = () => {
      if (settled) return;
      if (isQuitting() || signal?.aborted) return onAbort();
      if (Date.now() > deadline) return finish(new Error("服务启动超时"));
      const attempt = http.get(`http://127.0.0.1:${port}${healthPath}`, {
        headers: { Authorization: `Bearer ${apiToken}` },
      }, (response) => {
        response.resume();
        if (settled || request !== attempt) return;
        if (response.statusCode === 200) finish();
        else retry(attempt);
      });
      request = attempt;
      attempt.on("error", () => retry(attempt));
      attempt.setTimeout(1000, () => attempt.destroy());
    };
    child.once("exit", onClose);
    child.once("close", onClose);
    child.once("error", onError);
    signal?.addEventListener("abort", onAbort, { once: true });
    if (child.exitCode !== null || child.signalCode !== null) onClose(child.exitCode, child.signalCode);
    else check();
  });
}

function requestServiceShutdown(endpoint) {
  return new Promise((resolve, reject) => {
    const socket = net.createConnection(endpoint);
    let settled = false;
    let buffer = "";
    const timeout = setTimeout(
      () => finish(new Error("Suxuan 服务关闭请求超时")),
      1500,
    );
    const finish = (error) => {
      if (settled) return;
      settled = true;
      clearTimeout(timeout);
      socket.destroy();
      if (error) reject(error);
      else resolve();
    };
    socket.on("connect", () => {
      socket.write(
        JSON.stringify({
          jsonrpc: "2.0",
          id: "desktop-shutdown",
          method: "system.shutdown",
        }) + "\n",
      );
    });
    socket.on("data", (chunk) => {
      buffer += chunk.toString();
      const boundary = buffer.indexOf("\n");
      if (boundary < 0) return;
      const line = buffer.slice(0, boundary);
      try {
        const response = JSON.parse(line);
        if (response.jsonrpc !== "2.0" || response.id !== "desktop-shutdown") {
          throw new Error("Suxuan 服务关闭响应 ID 不匹配");
        }
        if (response.error) {
          throw new Error(response.error.message || "Suxuan 服务拒绝关闭");
        }
        finish();
      } catch (error) {
        finish(error instanceof Error ? error : new Error(String(error)));
      }
    });
    socket.on("error", (error) => finish(error));
    socket.on("close", () => {
      if (!settled) finish(new Error("Suxuan 服务关闭连接已断开"));
    });
  });
}

function waitForExit(child, timeoutMs) {
  return new Promise((resolve) => {
    if (child.exitCode !== null || child.signalCode !== null) {
      resolve(true);
      return;
    }
    let settled = false;
    const timeout = setTimeout(() => finish(false), timeoutMs);
    const finish = (exited) => {
      if (settled) return;
      settled = true;
      clearTimeout(timeout);
      child.removeListener("exit", onExit);
      resolve(exited);
    };
    const onExit = () => finish(true);
    child.once("exit", onExit);
  });
}

function forceKillProcessTree(child) {
  if (!child.pid) return Promise.resolve();
  if (process.platform !== "win32") {
    try {
      process.kill(-child.pid, "SIGKILL");
    } catch (error) {
      if (error && error.code !== "ESRCH") return Promise.reject(error);
    }
    return Promise.resolve();
  }
  return new Promise((resolve, reject) => {
    const killer = spawn("taskkill", ["/PID", String(child.pid), "/T", "/F"], {
      windowsHide: true,
      stdio: "ignore",
    });
    let settled = false;
    const finish = (error) => {
      if (settled) return;
      settled = true;
      if (error) reject(error);
      else resolve();
    };
    killer.once("error", finish);
    killer.once("close", (code) => {
      if (code === 0 || code === 128) finish();
      else finish(new Error(`taskkill 终止 Suxuan 进程树失败，退出码 ${code}`));
    });
  });
}

module.exports = {
  compactDiagnostics,
  findFreePort,
  forceKillProcessTree,
  requestServiceShutdown,
  waitForExit,
  waitForHealth,
};
