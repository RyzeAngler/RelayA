const assert = require("node:assert/strict");
const { EventEmitter } = require("node:events");
const fs = require("node:fs/promises");
const os = require("node:os");
const path = require("node:path");
const vm = require("node:vm");
const test = require("node:test");
const { developmentAddress, installShutdownHandlers } = require("../../desktop/runtime-policy.cjs");

test("packaged launch ignores development credentials and development URLs reject user information", () => {
  assert.equal(developmentAddress({ isPackaged: true, environment: { SUXUAN_DEV_URL: "bad url", SUXUAN_DEV_API_TOKEN: "secret" } }), null);
  for (const url of ["http://user:password@127.0.0.1:5173/", "http://user@localhost/", "https://127.0.0.1/", "http://attacker.invalid/"]) {
    assert.throws(() => developmentAddress({ isPackaged: false, environment: { SUXUAN_DEV_URL: url } }), /loopback HTTP without user information/);
  }
  const dev = developmentAddress({ isPackaged: false, environment: { SUXUAN_DEV_URL: "http://127.0.0.1:5173/", SUXUAN_DEV_API_TOKEN: "development-only" } });
  assert.equal(dev.address.origin, "http://127.0.0.1:5173");
  assert.equal(dev.externalHub.apiToken, "development-only");
});

test("SIGINT SIGTERM and repeated quit share one graceful shutdown and prevent premature exit", async () => {
  const app = new EventEmitter();
  const signals = new EventEmitter();
  let quitCalls = 0, stopped = 0, uiStopped = 0, prevented = 0, quitting = false;
  app.quit = () => { quitCalls++; app.emit("before-quit", { preventDefault: () => prevented++ }); };
  let release;
  const gate = new Promise((resolve) => { release = resolve; });
  const lifecycle = installShutdownHandlers({ app, signals, onQuitting: () => { quitting = true; },
    services: { async stop() { stopped++; await gate; } }, uiServer: { async stop() { uiStopped++; } } });
  signals.emit("SIGTERM");
  signals.emit("SIGINT");
  app.emit("before-quit", { preventDefault: () => prevented++ });
  app.emit("before-quit", { preventDefault: () => prevented++ });
  assert.equal(quitting, true);
  assert.equal(stopped, 1);
  assert.equal(uiStopped, 1);
  assert.equal(prevented, 2);
  assert.equal(quitCalls, 0);
  release();
  await lifecycle.shutdown();
  assert.equal(quitCalls, 1);
  assert.equal(prevented, 2);
});

test("main establishes service origin before opening and does not reactivate while quitting", async (t) => {
  const directory = await fs.mkdtemp(path.join(os.tmpdir(), "suxuan-main-"));
  t.after(() => fs.rm(directory, { recursive: true, force: true }));
  const app = new EventEmitter();
  Object.assign(app, { isPackaged: true, setName() {}, getPath: () => directory, commandLine: { getSwitchValue: () => "" },
    requestSingleInstanceLock: () => true, whenReady: () => Promise.resolve(), quit() {} });
  const calls = [];
  let origin;
  const services = { start(value) { origin = value; calls.push("start"); return Promise.resolve([]); }, stop: async () => {} };
  const window = { registerIpcHandlers() {}, focus() {}, async open() { assert.equal(origin, "http://127.0.0.1:45000"); calls.push("open"); } };
  const signals = new EventEmitter();
  Object.assign(signals, { env: { SUXUAN_DEV_URL: "http://attacker.invalid/", SUXUAN_DEV_API_TOKEN: "ignored" }, platform: "darwin", resourcesPath: directory });
  const electron = { app, BrowserWindow: { getAllWindows: () => [] }, dialog: { showMessageBox: async () => assert.fail("startup failed") }, ipcMain: {},
    Menu: { buildFromTemplate: () => ({ items: [{ submenu: { insert() {} } }] }), setApplicationMenu() {} }, MenuItem: class {} };
  const modules = {
    electron, "node:fs": require("node:fs"), "node:path": path,
    "./provider-environment.cjs": { buildProviderEnvironment: async () => ({}), createProviderEnvironmentResolver: (build) => build },
    "./codex-plugin.cjs": {}, "./runtime-policy.cjs": { developmentAddress, installShutdownHandlers: (options) => installShutdownHandlers({ ...options, signals }) },
    "./desktop-services.cjs": { createDesktopServices: () => services },
    "./ui-server.cjs": { createUiServer: () => ({ start: async () => ({ origin: "http://127.0.0.1:45000", url: "http://127.0.0.1:45000/" }), stop: async () => {} }) },
    "./window-manager.cjs": { createWindowManager: () => window },
  };
  vm.runInNewContext(await fs.readFile(path.resolve(__dirname, "../../desktop/main.cjs"), "utf8"), {
    require: (name) => { assert.ok(Object.hasOwn(modules, name), name); return modules[name]; }, process: signals, __dirname: directory, console,
  });
  await new Promise((resolve) => setImmediate(resolve));
  assert.deepEqual(calls, ["start", "open"]);
  signals.emit("SIGINT");
  app.emit("activate");
  await new Promise((resolve) => setImmediate(resolve));
  assert.deepEqual(calls, ["start", "open"]);
});
