const assert = require("node:assert/strict");
const { spawn } = require("node:child_process");
const { EventEmitter } = require("node:events");
const fs = require("node:fs/promises");
const os = require("node:os");
const path = require("node:path");
const vm = require("node:vm");
const { test } = require("node:test");
const { createDesktopServices } = require("../../desktop/desktop-services.cjs");
const { createWindowManager } = require("../../desktop/window-manager.cjs");
const { createUiServer } = require("../../desktop/ui-server.cjs");

function fakeElectron(services, showOpenDialog = async () => ({ filePaths: ["/project"] }), directoryOptions = {}) {
  const renderer = new EventEmitter();
  const handlers = new Map();
  let current;
  class BrowserWindow extends EventEmitter {
    constructor(options) {
      super(); current = this;
      this.options = options;
      this.focused = false;
      this.visible = false;
      this.minimized = false;
      this.webContents = new EventEmitter();
      this.webContents.mainFrame = { url: "" };
      this.webContents.setWindowOpenHandler = () => {};
      this.webContents.getURL = () => this.webContents.mainFrame.url;
      this.webContents.send = (channel, state) => renderer.emit(channel, {}, state);
    }
    isDestroyed() { return false; }
    async loadURL(url) { this.webContents.mainFrame.url = url; this.emit("ready-to-show"); }
    show() { this.visible = true; }
    hide() { this.visible = this.focused = false; }
    focus() { this.focused = true; }
    restore() { this.minimized = false; }
    isMinimized() { return this.minimized; }
    isFocused() { return this.focused; }
  }
  const manager = createWindowManager({ BrowserWindow, services, isQuitting: () => false, ...directoryOptions,
    dialog: { showOpenDialog },
    ipcMain: { handle: (channel, handler) => handlers.set(channel, handler) }, preloadPath: "/preload.cjs" });
  renderer.invoke = (channel, ...args) => Promise.resolve().then(() => handlers.get(channel)(
    { sender: current.webContents, senderFrame: current.webContents.mainFrame }, ...args));
  let bridge;
  return {
    manager, handlers, current: () => current,
    async preload() {
      vm.runInNewContext(await fs.readFile(path.resolve(__dirname, "../../desktop/preload.cjs"), "utf8"), {
        process: { defaultApp: false }, require: () => ({ ipcRenderer: renderer,
          contextBridge: { exposeInMainWorld: (_name, api) => { bridge = api; } } }),
      });
      return bridge;
    }, renderer,
  };
}

async function setup(t, { environment = {}, ...options } = {}) {
  const directory = await fs.mkdtemp(path.join(process.platform === "win32" ? os.tmpdir() : "/tmp", "ra-desktop-"));
  const failFile = path.join(directory, "fail-hub");
  const fixture = path.resolve(__dirname, "fixtures/service.cjs");
  const root = path.join(directory, "frontend");
  await fs.mkdir(root);
  await fs.writeFile(path.join(root, "index.html"), "Suxuan independent UI");
  const ui = createUiServer({ rootDirectory: root });
  const { origin } = await ui.start();
  const children = [];
  const invocations = [];
  const services = createDesktopServices({
    app: { getPath: () => directory }, resourcePath: () => fixture,
    buildProviderEnvironment: () => ({ ...process.env, FAIL_HUB_FILE: failFile, ...environment }), isQuitting: () => false,
    spawnProcess: (_binary, args, spawnOptions) => {
      invocations.push({ args, options: spawnOptions });
      const child = spawn(process.execPath, [fixture, ...args], spawnOptions);
      children.push(child);
      return child;
    },
    healthTimeoutMs: 3000, shutdownTimeoutMs: 1000, ...options,
  });
  t.after(async () => {
    const results = await Promise.allSettled([services.stop(), ui.stop()]);
    await fs.rm(directory, { recursive: true, force: true });
    const failures = results.filter((result) => result.status === "rejected").map((result) => result.reason);
    if (failures.length) throw new AggregateError(failures, "fixture cleanup failed");
  });
  return { origin, services, failFile, children, invocations };
}

test("Hub crash preserves UI and Studio and preload restarts Hub with fresh credentials", async (t) => {
  const { origin, services } = await setup(t);
  const electron = fakeElectron(services);
  electron.manager.registerIpcHandlers();
  await electron.manager.open({ url: `${origin}/` });
  const bridge = await electron.preload();
  await services.start(origin);
  const before = await bridge.services.getState();
  assert.equal(before.hub.status, "ready");
  assert.equal(before.studio.status, "ready");
  assert.match(before.hub.apiToken, /^[a-f0-9]{64}$/);
  assert.notEqual(before.hub.apiToken, before.studio.apiToken);
  const updates = [];
  const unsubscribe = bridge.services.onStateChange((state) => updates.push(state));
  const failed = new Promise((resolve) => {
    const remove = services.onStateChange((state) => {
      if (state.hub.status === "failed") { remove(); resolve(state); }
    });
  });
  await fetch(`${before.hub.baseUrl}/crash`, { headers: { Authorization: `Bearer ${before.hub.apiToken}` } });
  const failure = await failed;
  assert.equal(failure.studio.status, "ready");
  assert.equal(failure.hub.apiToken, "");
  assert.match(failure.hub.diagnostics, /已退出/);
  assert.equal(await (await fetch(origin)).text(), "Suxuan independent UI");
  assert.equal((await fetch(`${failure.studio.baseUrl}/api/studio/v1/health`, {
    headers: { Authorization: `Bearer ${failure.studio.apiToken}` },
  })).status, 200);
  assert.ok(updates.some((state) => state.hub.status === "failed" && state.studio.status === "ready"));
  const recovered = await bridge.services.restart("hub");
  assert.equal(recovered.hub.status, "ready");
  assert.notEqual(recovered.hub.baseUrl, before.hub.baseUrl);
  assert.notEqual(recovered.hub.apiToken, before.hub.apiToken);
  assert.equal(recovered.studio.pid, before.studio.pid);
  assert.equal((await fetch(`${recovered.hub.baseUrl}/api/v1/health`, {
    headers: { Authorization: `Bearer ${recovered.hub.apiToken}` },
  })).status, 200);
  assert.equal((await fetch(`${recovered.hub.baseUrl}/private`, {
    headers: { Authorization: `Bearer ${before.hub.apiToken}` },
  })).status, 401);
  unsubscribe();
  assert.equal(electron.renderer.listenerCount("suxuan:services:state-change"), 0);
});

test("Hub startup failure remains isolated and can recover through IPC retry", async (t) => {
  const { origin, services, failFile } = await setup(t);
  await fs.writeFile(failFile, "occupied");
  const results = await services.start(origin);
  assert.equal(results[0].status, "rejected");
  assert.equal(services.getState().hub.status, "failed");
  assert.match(services.getState().hub.diagnostics, /fixture hub port conflict/);
  assert.equal(services.getState().studio.status, "ready");
  assert.equal((await fetch(origin)).status, 200);
  await fs.unlink(failFile);
  assert.equal((await services.restart("hub")).hub.status, "ready");
});

test("Desktop IPC rejects another sender, a subframe, changed origin and unknown service", async () => {
  const services = { getState: () => ({ hub: {}, studio: {} }), onStateChange: () => () => {}, restart: async () => ({}) };
  const electron = fakeElectron(services);
  electron.manager.registerIpcHandlers();
  await electron.manager.open({ url: "http://127.0.0.1:45000/" });
  const window = electron.current();
  const valid = { sender: window.webContents, senderFrame: window.webContents.mainFrame };
  for (const channel of ["suxuan:services:get-state", "suxuan:services:restart", "suxuan:select-directory", "suxuan:select-file", "suxuan:open-adapter-directory", "suxuan:notify"]) {
    const handler = electron.handlers.get(channel);
    await assert.rejects(async () => handler({ ...valid, sender: {} }, "hub"), /invalid desktop IPC sender/);
    await assert.rejects(async () => handler({ ...valid, senderFrame: { url: "http://127.0.0.1:45000/frame" } }, "hub"), /invalid desktop IPC sender/);
    window.webContents.mainFrame.url = "http://attacker.invalid/";
    await assert.rejects(async () => handler(valid, "hub"), /invalid desktop IPC sender/);
    window.webContents.mainFrame.url = "http://127.0.0.1:45000/";
  }
  assert.throws(() => electron.handlers.get("suxuan:services:restart")(valid, "unknown"), /invalid service name/);
  assert.deepEqual(await electron.handlers.get("suxuan:services:get-state")(valid), services.getState());
  assert.equal(await electron.handlers.get("suxuan:select-directory")(valid), "/project");
});

test("window chrome retains renderer isolation on macOS and Windows", async () => {
  for (const platform of ["darwin", "win32"]) {
    const electron = fakeElectron({}, undefined, { platform });
    const { options } = await electron.manager.open({ url: "http://127.0.0.1:45000/" });
    assert.equal(options.backgroundColor, "#00000000");
    assert.deepEqual(options.webPreferences, { contextIsolation: true, nodeIntegration: false, sandbox: true, preload: "/preload.cjs" });
    if (platform === "darwin") {
      assert.equal(options.titleBarStyle, "hiddenInset");
      assert.deepEqual(options.trafficLightPosition, { x: 14, y: 14 });
      assert.equal(options.vibrancy, "under-window");
      assert.equal(options.visualEffectState, "active");
    } else {
      assert.equal(options.titleBarStyle, "hidden");
      assert.equal(options.backgroundMaterial, "mica");
      assert.equal(options.titleBarOverlay.height, 36);
    }
  }
});

test("close hides the window while both services stay ready; notification click restores it", async (t) => {
  const { origin, services } = await setup(t);
  const shown = [];
  let quitting = false;
  class Notification extends EventEmitter {
    static isSupported() { return true; }
    constructor(options) { super(); this.options = options; }
    show() { shown.push(this); }
  }
  const electron = fakeElectron(services, undefined, { Notification, isQuitting: () => quitting });
  electron.manager.registerIpcHandlers();
  const window = await electron.manager.open({ url: origin });
  const bridge = await electron.preload();
  await services.start(origin);
  const before = services.getState();
  window.focus();
  assert.equal(await bridge.notify({ status: "completed", title: "设计评审" }), false);
  let prevented = 0;
  window.emit("close", { preventDefault() { prevented++; } });
  assert.equal(prevented, 1);
  assert.equal(window.visible, false);
  const after = services.getState();
  for (const name of ["hub", "studio"]) {
    assert.equal(after[name].status, "ready");
    assert.equal(after[name].pid, before[name].pid);
    process.kill(after[name].pid, 0);
  }
  for (const payload of [undefined, { status: "running", title: "A" }, { status: "failed", title: " " }, { status: "failed", title: "a".repeat(161) }]) {
    await assert.rejects(bridge.notify(payload), /invalid run notification/);
  }
  for (const [status, title] of [["completed", "任务已完成"], ["failed", "任务执行失败"]]) {
    assert.equal(await bridge.notify({ status, title: "设计评审" }), true);
    assert.deepEqual(shown.at(-1).options, { title, body: "设计评审" });
  }
  window.minimized = true;
  shown.at(-1).emit("click");
  assert.equal(window.visible, true);
  assert.equal(window.focused, true);
  assert.equal(window.minimized, false);
  quitting = true;
  window.emit("close", { preventDefault() { prevented++; } });
  assert.equal(prevented, 1);
});

test("Path picker preload uses scoped single-selection native dialogs", async () => {
  const services = { onStateChange: () => () => {} };
  const absolute = path.resolve("project");
  const responses = [{ filePaths: [absolute] }, { canceled: true, filePaths: [] }, { filePaths: [absolute, absolute] }];
  const options = [];
  const electron = fakeElectron(services, async (_window, option) => {
    options.push(option);
    return responses.shift();
  });
  electron.manager.registerIpcHandlers();
  await electron.manager.open({ url: "http://127.0.0.1:45000/" });
  const bridge = await electron.preload();
  assert.equal(await bridge.selectDirectory({ defaultPath: absolute, allowCreate: true }), absolute);
  assert.equal(await bridge.selectFile({ title: "选择 CLI 路径" }), null);
  assert.equal(await bridge.selectFile(), null);
  await assert.rejects(bridge.selectDirectory({ defaultPath: "relative" }), /invalid desktop picker options/);
  assert.deepEqual(options[0].properties, ["openDirectory", "createDirectory"]);
  assert.equal(options[0].defaultPath, absolute);
  assert.deepEqual(options[1].properties, ["openFile"]);
  assert.equal(options[1].title, "选择 CLI 路径");
});


test("Health timeout exposes failure and reaps the unready child", async (t) => {
  const { origin, services, children } = await setup(t, {
    environment: { HEALTH_UNAVAILABLE: "1" }, healthTimeoutMs: 1200,
  });
  const results = await services.start(origin);
  assert.equal(results[0].status, "rejected");
  assert.equal(services.getState().hub.status, "failed");
  assert.match(services.getState().hub.diagnostics, /服务启动超时/);
  assert.equal(services.getState().hub.apiToken, "");
  assert.equal(services.getState().studio.status, "ready");
  assert.ok(children.some((child) => child.signalCode === "SIGKILL" || child.exitCode !== null));
});

test("Shutdown timeout force-kills the service process tree", async (t) => {
  const pidDirectory = await fs.mkdtemp(path.join(os.tmpdir(), "ra-descendant-"));
  const pidFile = path.join(pidDirectory, "pid");
  t.after(() => fs.rm(pidDirectory, { recursive: true, force: true }));
  const { origin, services } = await setup(t, {
    environment: { IGNORE_SHUTDOWN: "1", DESCENDANT_PID_FILE: pidFile }, shutdownTimeoutMs: 30,
  });
  await services.start(origin);
  const descendantPid = Number(await fs.readFile(pidFile, "utf8"));
  assert.ok(descendantPid > 0);
  process.kill(descendantPid, 0);
  await services.stop();
  assert.equal(services.getState().hub.status, "stopped");
  assert.equal(services.getState().studio.status, "stopped");
  await assert.rejects(async () => {
    // The OS may need a scheduling turn to reap the killed descendant.
    for (let attempt = 0; attempt < 50; attempt += 1) {
      try { process.kill(descendantPid, 0); }
      catch (error) { throw error; }
      await new Promise((resolve) => setTimeout(resolve, 20));
    }
  }, { code: "ESRCH" });
});

test("services use stdin-only credentials, publish them only ready and share one asynchronous environment", async (t) => {
  let release;
  const environmentGate = new Promise((resolve) => { release = resolve; });
  let resolutions = 0;
  const { services, origin, invocations } = await setup(t, {
    async buildProviderEnvironment() {
      resolutions++;
      await environmentGate;
      return { ...process.env, SUXUAN_API_TOKEN: "inherited-hub", SUXUAN_STUDIO_API_TOKEN: "inherited-studio", SUXUAN_DEV_API_TOKEN: "dev-hub", VITE_SUXUAN_API_TOKEN: "vite-hub", VITE_SUXUAN_STUDIO_API_TOKEN: "vite-studio", ECHO_SHUTDOWN_TOKEN: "1" };
    },
  });
  const states = [];
  services.onStateChange((snapshot) => states.push(snapshot));
  const started = services.start(origin);
  await new Promise((resolve) => setImmediate(resolve));
  assert.equal(resolutions, 1);
  assert.equal(invocations.length, 0);
  assert.equal(services.getState().hub.apiToken, "");
  release();
  await started;
  const ready = services.getState();
  assert.equal(invocations.length, 2);
  for (const invocation of invocations) {
    const name = invocation.args.includes("-user-adapter-dir") ? "studio" : "hub";
    const index = invocation.args.indexOf("-db");
    assert.notEqual(index, -1);
    assert.equal(ready[name].databasePath, path.join(invocation.options.cwd, name + ".db"));
    assert.equal(ready[name].databasePath, invocation.args[index + 1]);
    assert.ok(invocation.args.includes("-api-token-stdin"));
    assert.equal(invocation.args.includes("-api-token"), false);
    assert.equal(invocation.options.stdio[0], "pipe");
    assert.equal(invocation.options.detached, process.platform !== "win32");
    assert.equal(invocation.options.env.SUXUAN_API_TOKEN, undefined);
    assert.equal(invocation.options.env.SUXUAN_STUDIO_API_TOKEN, undefined);
    for (const key of ["SUXUAN_DEV_API_TOKEN", "VITE_SUXUAN_API_TOKEN", "VITE_SUXUAN_STUDIO_API_TOKEN"]) assert.equal(invocation.options.env[key], undefined);
    for (const state of Object.values(ready)) assert.equal(JSON.stringify(invocation).includes(state.apiToken), false);
  }
  assert.equal((await fetch(`${ready.hub.baseUrl}/api/v1/health`)).status, 200);
  assert.equal((await fetch(`${ready.studio.baseUrl}/api/studio/v1/health`)).status, 401);
  await services.stop();
  for (const snapshot of states) for (const state of Object.values(snapshot)) {
    if (state.status !== "ready") assert.equal(state.apiToken, "");
    assert.equal(state.diagnostics.includes(ready.hub.apiToken), false);
    assert.equal(state.diagnostics.includes(ready.studio.apiToken), false);
  }
  assert.match(services.getState().hub.diagnostics, /retiring bearer \[redacted\]/);
});

test("navigation and redirect guards reject malformed and credentialed URLs and destroyed windows", async () => {
  let broadcast;
  const services = { getState: () => ({}), onStateChange: (callback) => { broadcast = callback; }, restart: async () => ({}) };
  const electron = fakeElectron(services);
  electron.manager.registerIpcHandlers();
  await electron.manager.open({ url: "http://127.0.0.1:45000/" });
  const window = electron.current();
  for (const type of ["will-navigate", "will-redirect"]) {
    for (const url of ["not a url", "javascript:alert(1)", "http://attacker.invalid/", "http://user@127.0.0.1:45000/"]) {
      let blocked = false;
      assert.doesNotThrow(() => window.webContents.emit(type, { preventDefault() { blocked = true; } }, url));
      assert.equal(blocked, true, `${type}: ${url}`);
    }
    let blocked = false;
    window.webContents.emit(type, { preventDefault() { blocked = true; } }, "http://127.0.0.1:45000/settings");
    assert.equal(blocked, false);
  }
  window.webContents.mainFrame.url = "invalid";
  assert.doesNotThrow(() => broadcast({}));
  assert.throws(() => electron.handlers.get("suxuan:services:get-state")({ sender: window.webContents, senderFrame: window.webContents.mainFrame }), /invalid desktop IPC sender/);
  window.isDestroyed = () => true;
  assert.equal(electron.manager.getWindow(), undefined);
});

test("Windows service pipes isolate userData roots and service names with a stable hash", () => {
  const { serviceIpcPath } = require("../../desktop/service-manager.cjs");
  const hub = serviceIpcPath("C:\\Users\\Alice\\Suxuan\\data", "hub", "win32");
  assert.match(hub, /^\\\\\.\\pipe\\suxuan-hub-[a-f0-9]{16}$/);
  assert.equal(hub, serviceIpcPath("c:\\users\\alice\\suxuan\\DATA", "hub", "win32"));
  assert.notEqual(hub, serviceIpcPath("C:\\Users\\Bob\\Suxuan\\data", "hub", "win32"));
  assert.notEqual(hub, serviceIpcPath("C:\\Users\\Alice\\Suxuan\\data", "studio", "win32"));
});

test("Windows IPC hashing folds ASCII only and preserves Unicode with fixed cross-language vectors", () => {
  const { serviceIpcPath } = require("../../desktop/service-manager.cjs");
  const first = serviceIpcPath("C:\\Users\\İΣABC\\Suxuan\\data", "hub", "win32");
  const second = serviceIpcPath("C:\\Users\\ΟΣ\\Suxuan\\data", "hub", "win32");
  assert.equal(first, serviceIpcPath("c:\\users\\İΣabc\\suxuan\\DATA", "hub", "win32"));
  assert.notEqual(first, serviceIpcPath("C:\\Users\\i̇σabc\\Suxuan\\data", "hub", "win32"));
  assert.equal(first, String.raw`\\.\pipe\suxuan-hub-ec4374ee1591e2ba`);
  assert.equal(second, String.raw`\\.\pipe\suxuan-hub-1081e30b19334c4d`);
});

test("adapter directory is chosen by the main process and shell errors reach the caller", async (t) => {
  const userDataDir = await fs.mkdtemp(path.join(os.tmpdir(), "suxuan-desktop-"));
  t.after(() => fs.rm(userDataDir, { recursive: true, force: true }));
  let diagnostic = "";
  const opened = [];
  const electron = fakeElectron({ onStateChange() {} }, undefined, { userDataDir,
    shell: { openPath: async directory => { opened.push(directory); return diagnostic; } } });
  electron.manager.registerIpcHandlers();
  const window = await electron.manager.open({ url: "http://127.0.0.1:45000/" });
  const bridge = await electron.preload();
  const directory = path.join(userDataDir, "adapters");
  assert.equal(await bridge.openAdapterDirectory(), directory);
  assert.ok((await fs.stat(directory)).isDirectory());
  const event = { sender: window.webContents, senderFrame: window.webContents.mainFrame };
  await assert.rejects(electron.handlers.get("suxuan:open-adapter-directory")(event, userDataDir), /does not accept arguments/);
  assert.deepEqual(opened, [directory]);
  diagnostic = "file manager unavailable";
  await assert.rejects(bridge.openAdapterDirectory(), /file manager unavailable/);
});

test("external Hub has no managed database location", async (t) => {
  const { services, origin } = await setup(t);
  await services.start(origin, { status: "ready", baseUrl: origin, apiToken: "external" });
  const { hub, studio } = services.getState();
  assert.equal(Object.hasOwn(hub, "databasePath"), false);
  assert.equal(studio.status, "ready");
  assert.equal(path.basename(studio.databasePath), "studio.db");
});
