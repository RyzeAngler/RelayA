const { spawn } = require("node:child_process");
const { randomBytes } = require("node:crypto");
const fs = require("node:fs");
const http = require("node:http");
const net = require("node:net");
const path = require("node:path");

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

function waitForHealth(port, child, getDiagnostics, isQuitting) {
  return new Promise((resolve, reject) => {
    const deadline = Date.now() + 15000;
    let timer;
    let settled = false;
    const finish = (error) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      child.removeListener("close", onClose);
      child.removeListener("error", onError);
      if (error) reject(error);
      else resolve();
    };
    const onClose = (code, signal) => {
      if (isQuitting()) return;
      const reason = signal
        ? `信号 ${signal}`
        : `退出码 ${code === null ? "未知" : code}`;
      const detail = compactDiagnostics(getDiagnostics ? getDiagnostics() : "");
      finish(
        new Error(
          `RelayA 服务提前退出（${reason}）${detail ? `：${detail}` : ""}`,
        ),
      );
    };
    const onError = (error) =>
      finish(new Error(`RelayA 服务启动失败：${error.message}`));
    const check = () => {
      if (Date.now() > deadline) {
        finish(new Error("RelayA 服务启动超时"));
        return;
      }
      const request = http.get(
        `http://127.0.0.1:${port}/api/v1/health`,
        (response) => {
          response.resume();
          if (response.statusCode === 200) {
            finish();
            return;
          }
          timer = setTimeout(check, 150);
        },
      );
      request.on("error", () => {
        timer = setTimeout(check, 150);
      });
      request.setTimeout(1000, () => request.destroy());
    };
    child.once("close", onClose);
    child.once("error", onError);
    check();
  });
}

function requestHubShutdown(endpoint) {
  return new Promise((resolve, reject) => {
    const socket = net.createConnection(endpoint);
    let settled = false;
    let buffer = "";
    const timeout = setTimeout(
      () => finish(new Error("RelayA 服务关闭请求超时")),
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
        if (response.id !== "desktop-shutdown") {
          throw new Error("RelayA 服务关闭响应 ID 不匹配");
        }
        if (response.error) {
          throw new Error(response.error.message || "RelayA 服务拒绝关闭");
        }
        finish();
      } catch (error) {
        finish(error instanceof Error ? error : new Error(String(error)));
      }
    });
    socket.on("error", (error) => finish(error));
    socket.on("close", () => {
      if (!settled) finish(new Error("RelayA 服务关闭连接已断开"));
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
      else finish(new Error(`taskkill 终止 RelayA 进程树失败，退出码 ${code}`));
    });
  });
}

function createHubProcessManager({
  app,
  resourcePath,
  buildProviderEnvironment,
  isQuitting,
}) {
  let hubProcess;
  let hubPort;
  let hubIpcPath;
  let apiToken;
  let stopHubPromise;

  function resolveHubBinary() {
    const name = process.platform === "win32" ? "relay-hub.exe" : "relay-hub";
    return resourcePath("relay-hub", name);
  }

  async function start() {
    if (hubProcess && !hubProcess.killed && hubPort && apiToken) {
      return { port: hubPort, apiToken };
    }

    const binary = resolveHubBinary();
    if (!fs.existsSync(binary)) {
      throw new Error(`找不到 RelayA 服务文件：${binary}`);
    }

    const dataRoot = path.join(app.getPath("userData"), "data");
    const dataDir = path.join(dataRoot, "runtime");
    const fileDir = path.join(dataRoot, "files");
    const dbPath = path.join(dataRoot, "relaya.db");
    const ipcPath =
      process.platform === "win32"
        ? "\\\\.\\pipe\\relaya-hub"
        : path.join(dataRoot, "relaya.sock");
    const staticDir = resourcePath("frontend");
    fs.mkdirSync(dataRoot, { recursive: true });
    fs.mkdirSync(dataDir, { recursive: true });
    fs.mkdirSync(fileDir, { recursive: true });
    hubIpcPath = ipcPath;

    const port = await findFreePort();
    apiToken = randomBytes(32).toString("hex");
    const args = [
      "-db",
      dbPath,
      "-ipc",
      ipcPath,
      "-data-dir",
      dataDir,
      "-file-dir",
      fileDir,
      "-static-dir",
      staticDir,
      "-http",
      `127.0.0.1:${port}`,
      "-name",
      "RelayA",
      "-api-token",
      apiToken,
    ];
    hubProcess = spawn(binary, args, {
      cwd: dataRoot,
      env: buildProviderEnvironment(),
      windowsHide: true,
      detached: process.platform !== "win32",
      stdio: ["ignore", "pipe", "pipe"],
    });
    let hubDiagnostics = "";
    const recordHubOutput = (chunk, writer) => {
      const value = chunk.toString();
      hubDiagnostics = (hubDiagnostics + value).slice(-12000);
      writer(`[relay-hub] ${value}`);
    };
    hubProcess.stdout.on("data", (chunk) =>
      recordHubOutput(chunk, console.log),
    );
    hubProcess.stderr.on("data", (chunk) =>
      recordHubOutput(chunk, console.error),
    );
    await waitForHealth(port, hubProcess, () => hubDiagnostics, isQuitting);
    hubPort = port;
    return { port, apiToken };
  }

  function stop() {
    if (stopHubPromise) return stopHubPromise;
    if (!hubProcess) return Promise.resolve();
    const child = hubProcess;
    const endpoint = hubIpcPath;
    stopHubPromise = (async () => {
      try {
        await requestHubShutdown(endpoint);
      } catch (error) {
        console.error("RelayA graceful shutdown failed", error);
      }
      if (!(await waitForExit(child, 5000))) {
        try {
          await forceKillProcessTree(child);
        } catch (error) {
          console.error("RelayA process tree termination failed", error);
          child.kill("SIGKILL");
        }
        await waitForExit(child, 2000);
      }
      if (hubProcess === child) {
        hubProcess = undefined;
        hubPort = undefined;
        hubIpcPath = undefined;
      }
    })().finally(() => {
      stopHubPromise = undefined;
    });
    return stopHubPromise;
  }

  return { start, stop };
}

module.exports = {
  compactDiagnostics,
  createHubProcessManager,
  findFreePort,
  forceKillProcessTree,
  requestHubShutdown,
  waitForExit,
  waitForHealth,
};
