const assert = require("node:assert/strict");
const { EventEmitter } = require("node:events");
const { PassThrough } = require("node:stream");
const fs = require("node:fs/promises");
const os = require("node:os");
const path = require("node:path");
const http = require("node:http");
const net = require("node:net");
const test = require("node:test");
const { createServiceManager } = require("../../desktop/service-manager.cjs");

async function fixtureManager(t) {
  const directory = await fs.mkdtemp(path.join(os.tmpdir(), "suxuan-manager-"));
  t.after(() => fs.rm(directory, { recursive: true, force: true }));
  const child = Object.assign(new EventEmitter(), { exitCode: null, signalCode: null,
    stdin: new PassThrough(), stdout: new PassThrough(), stderr: new PassThrough() });
  t.mock.method(http, "get", (_url, _options, callback) => {
    const request = Object.assign(new EventEmitter(), { destroy() {}, setTimeout() {} });
    setImmediate(() => callback({ statusCode: 200, resume() {} }));
    return request;
  });
  t.mock.method(net, "createConnection", () => {
    const socket = Object.assign(new EventEmitter(), { destroy() {}, write() {
      socket.emit("data", Buffer.from('{"jsonrpc":"2.0","id":"desktop-shutdown","result":{}}\n'));
    } });
    queueMicrotask(() => socket.emit("connect"));
    return socket;
  });
  const manager = createServiceManager({ name: "studio", app: { getPath: () => directory },
    resourcePath: () => __filename, isQuitting: () => false, buildProviderEnvironment: async () => ({}), spawnProcess: () => child });
  return { manager, child };
}

test("service exit is detected without waiting for inherited stdio to close and diagnostics redact split tokens", async (t) => {
  const { manager, child } = await fixtureManager(t);
  const ready = await manager.start("http://127.0.0.1:45000");
  child.stderr.emit("data", Buffer.from(`retiring ${ready.apiToken.slice(0, 30)}`));
  child.stderr.emit("data", Buffer.from(`${ready.apiToken.slice(30)}\n`));
  child.exitCode = 9;
  child.emit("exit", 9, null);
  const failed = manager.getState();
  assert.equal(failed.status, "failed");
  assert.equal(failed.apiToken, "");
  assert.match(failed.diagnostics, /retiring \[redacted\]/);
  assert.equal(failed.diagnostics.includes(ready.apiToken), false);
  await manager.stop();
});

test("service graceful shutdown reserves twenty-five seconds for Go HTTP and parallel child cleanup", async (t) => {
  const { manager, child } = await fixtureManager(t);
  await manager.start("http://127.0.0.1:45000");
  t.mock.timers.enable({ apis: ["setTimeout"] });
  let finished = false;
  const stopping = manager.stop().then(() => { finished = true; }, (error) => { finished = true; return error; });
  await new Promise((resolve) => setImmediate(resolve));
  t.mock.timers.tick(24999);
  await new Promise((resolve) => setImmediate(resolve));
  assert.equal(finished, false);
  assert.equal(manager.getState().status, "stopping");
  child.exitCode = 0;
  child.emit("exit", 0, null);
  assert.equal(await stopping, undefined);
  assert.equal(manager.getState().status, "stopped");
});
