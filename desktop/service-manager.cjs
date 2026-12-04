const { spawn } = require("node:child_process");
const { createHash, randomBytes } = require("node:crypto");
const fs = require("node:fs");
const path = require("node:path");
const {
  compactDiagnostics, findFreePort, forceKillProcessTree,
  requestServiceShutdown, waitForExit, waitForHealth,
} = require("./service-transport.cjs");

const { withoutManagementTokens } = require("./provider-environment.cjs");

function serviceIpcPath(dataRoot, name, platform = process.platform) {
  const normalized = platform === "win32" ? path.win32.resolve(dataRoot).replace(/[A-Z]/g, (value) => value.toLowerCase()) : path.resolve(dataRoot);
  const hash = createHash("sha256").update(normalized).digest("hex").slice(0, 16);
  return platform === "win32" ? `\\\\.\\pipe\\suxuan-${name}-${hash}` : path.join(dataRoot, specifications[name].socket);
}

const specifications = {
  hub: { binary: "suxuan-hub", database: "hub.db", socket: "hub.sock", health: "/api/v1/health" },
  studio: { binary: "suxuan-studio", database: "studio.db", socket: "studio.sock", health: "/api/studio/v1/health" },
};

function createServiceManager({
  name, app, resourcePath, buildProviderEnvironment, isQuitting,
  spawnProcess = spawn, healthTimeoutMs = 15000, shutdownTimeoutMs = 25000, platform = process.platform,
}) {
  const spec = specifications[name];
  if (!spec) throw new Error(`unknown service: ${name}`);
  const dataRoot = path.join(app.getPath("userData"), "data");
  const databasePath = path.join(dataRoot, spec.database);
  let child;
  let ipcPath;
  let controller;
  let sequence = Promise.resolve();
  let diagnostics = "";
  let origin;
  let previousPort;
  let activeToken = "";
  const listeners = new Set();
  let state = { databasePath, status: "stopped", baseUrl: "", apiToken: "", diagnostics: "", pid: 0 };

  function publish(update) {
    state = { ...state, ...update };
    for (const listener of listeners) listener(getState());
  }
  function getState() { return { ...state }; }
  function onStateChange(listener) {
    listeners.add(listener);
    return () => listeners.delete(listener);
  }
  function enqueue(operation) {
    const result = sequence.then(operation);
    sequence = result.catch(() => {}); // The caller retains the rejected result; keep the queue usable.
    return result;
  }
  function redact(value, token = activeToken) {
    return token ? String(value).split(token).join("[redacted]") : String(value);
  }
  function record(value, token) {
    diagnostics = redact(diagnostics + value, token).slice(-12000);
  }
  function launchConfiguration(uiOrigin, port) {
    fs.mkdirSync(dataRoot, { recursive: true });
    ipcPath = serviceIpcPath(dataRoot, name, platform);
    const args = ["-db", databasePath, "-ipc", ipcPath,
      "-http", `127.0.0.1:${port}`, "-api-token-stdin", "-allowed-origin", uiOrigin];
    if (name === "hub") {
      const runtime = path.join(dataRoot, "runtime");
      const files = path.join(dataRoot, "files");
      fs.mkdirSync(runtime, { recursive: true });
      fs.mkdirSync(files, { recursive: true });
      args.push("-data-dir", runtime, "-file-dir", files, "-name", "Suxuan");
    }
    if (name === "studio") args.push("-user-adapter-dir", path.join(app.getPath("userData"), "adapters"), "-bundled-adapter-dir", resourcePath("adapters"));
    return { args, dataRoot };
  }
  async function cleanupProcess(current) {
    await forceKillProcessTree(current);
    if (!(await waitForExit(current, 2000))) throw new Error(`${spec.binary} 进程未退出`);
  }
  async function launch(uiOrigin) {
    if (isQuitting()) throw new Error("应用正在退出");
    if (state.status === "ready") return getState();
    origin = uiOrigin || origin;
    const url = new URL(origin);
    if (url.protocol !== "http:" || !["127.0.0.1", "localhost", "[::1]"].includes(url.hostname)
      || url.origin !== origin) throw new Error("UI origin must be an exact loopback HTTP origin");
    if (child) await shutdown();
    diagnostics = "";
    publish({ status: "starting", baseUrl: "", apiToken: "", diagnostics: "", pid: 0 });
    try {
      const binaryName = spec.binary + (platform === "win32" ? ".exe" : "");
      const binary = resourcePath(spec.binary, binaryName);
      if (!fs.existsSync(binary)) throw new Error(`找不到服务文件：${binary}`);
      let port = await findFreePort();
      while (port === previousPort) port = await findFreePort();
      previousPort = port;
      const apiToken = randomBytes(32).toString("hex");
      activeToken = apiToken;
      const configuration = launchConfiguration(origin, port);
      const environment = withoutManagementTokens(await buildProviderEnvironment());
      if (isQuitting()) throw new Error("应用正在退出");
      controller = new AbortController();
      child = spawnProcess(binary, configuration.args, {
        cwd: configuration.dataRoot, env: environment,
        windowsHide: true, detached: platform !== "win32", stdio: ["pipe", "pipe", "pipe"],
      });
      const current = child;
      const startupController = controller;
      publish({ pid: current.pid || 0 });
      current.stdout.on("data", (chunk) => record(chunk.toString(), apiToken));
      current.stderr.on("data", (chunk) => record(chunk.toString(), apiToken));
      current.on("error", (error) => record(`${error.message}\n`, apiToken));
      const onExit = (code, signal) => {
        if (child !== current || state.status === "stopping" || state.status === "stopped" || state.status === "failed") return;
        const wasReady = state.status === "ready";
        const detail = compactDiagnostics(diagnostics);
        publish({ status: "failed", apiToken: "", baseUrl: "", pid: 0,
          diagnostics: `${spec.binary} 已退出（${signal || code}）${detail ? `：${detail}` : ""}` });
        if (wasReady) {
          void enqueue(async () => {
            if (child !== current) return;
            await cleanupProcess(current);
            child = undefined;
          }).catch((error) => {
            record(`\n清理失败：${error.message}`);
            publish({ diagnostics: `${state.diagnostics}\n${error.message}` });
          });
        }
      };
      current.on("exit", onExit);
      current.on("close", onExit);
      current.stdin.on("error", (error) => { record(`Token pipe failed: ${error.message}\n`, apiToken); startupController.abort(); });
      current.stdin.end(`${apiToken}\n`);
      await waitForHealth(port, current, () => diagnostics, isQuitting,
        { apiToken, healthPath: spec.health, signal: controller.signal, timeoutMs: healthTimeoutMs });
      if (current.exitCode !== null || current.signalCode !== null) throw new Error("服务已退出");
      publish({ status: "ready", baseUrl: `http://127.0.0.1:${port}`, apiToken, diagnostics: "" });
      return getState();
    } catch (error) {
      const current = child;
      if (current) {
        try {
          await cleanupProcess(current);
          if (child === current) child = undefined;
        } catch (cleanupError) { record(`\n清理失败：${cleanupError.message}`); }
      }
      publish({ status: "failed", baseUrl: "", apiToken: "", pid: 0,
        diagnostics: `${redact(error.message)}${diagnostics ? `\n${compactDiagnostics(diagnostics)}` : ""}` });
      throw new Error(redact(error.message));
    } finally { controller = undefined; }
  }
  async function shutdown() {
    const current = child;
    if (!current) {
      publish({ status: "stopped", baseUrl: "", apiToken: "", pid: 0 });
      return;
    }
    publish({ status: "stopping", apiToken: "", baseUrl: "" });
    try {
      if (current.exitCode === null && current.signalCode === null) {
        try { await requestServiceShutdown(ipcPath); }
        catch (error) { record(`\n优雅关闭失败：${error.message}`); }
        await waitForExit(current, shutdownTimeoutMs);
      }
      await cleanupProcess(current);
      child = undefined;
      publish({ status: "stopped", pid: 0, diagnostics: compactDiagnostics(diagnostics) });
    } catch (error) {
      publish({ status: "failed", diagnostics: redact(error.message) });
      throw error;
    }
  }
  return {
    getState, onStateChange,
    start: (uiOrigin) => enqueue(() => launch(uiOrigin)),
    stop: () => { controller?.abort(); return enqueue(shutdown); },
    restart: (uiOrigin) => {
      controller?.abort();
      return enqueue(async () => { await shutdown(); return launch(uiOrigin); });
    },
  };
}

module.exports = { createServiceManager, serviceIpcPath };
