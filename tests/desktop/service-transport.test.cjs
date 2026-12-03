const assert = require("node:assert/strict");
const test = require("node:test");
const { compactDiagnostics } = require("../../desktop/service-transport.cjs");

test("compactDiagnostics keeps the last three non-empty trimmed lines within the 4000-char bound", () => {
  const input = "\n  line1  \n\nline2\r\nline3\n  line4 \n";
  assert.equal(compactDiagnostics(input), "line2\nline3\nline4");
  assert.equal(compactDiagnostics(""), "");
  const huge = "a".repeat(5000);
  assert.equal(compactDiagnostics(huge).length, 4000);
});

test("health retries own one timer and ignore retired request errors and cancellation", async (t) => {
  const { EventEmitter } = require("node:events");
  const http = require("node:http");
  const { waitForHealth } = require("../../desktop/service-transport.cjs");
  t.mock.timers.enable({ apis: ["setTimeout", "Date"] });
  const requests = [];
  t.mock.method(http, "get", (_url, _options, callback) => {
    const request = new EventEmitter();
    request.destroy = () => { request.destroyed = true; };
    request.setTimeout = () => {};
    requests.push({ request, callback });
    return request;
  });
  const child = Object.assign(new EventEmitter(), { exitCode: null, signalCode: null });
  const controller = new AbortController();
  const pending = waitForHealth(1234, child, () => "", () => false, { signal: controller.signal });
  requests[0].request.emit("error", new Error("first"));
  requests[0].request.emit("error", new Error("duplicate"));
  t.mock.timers.tick(100);
  assert.equal(requests.length, 2);
  requests[0].request.emit("error", new Error("retired"));
  t.mock.timers.tick(100);
  assert.equal(requests.length, 2);
  assert.equal(requests[1].request.destroyed, undefined);
  controller.abort();
  await assert.rejects(pending, /已取消/);
  requests[1].request.emit("error", new Error("after abort"));
  t.mock.timers.tick(1000);
  assert.equal(requests.length, 2);
  assert.equal(child.listenerCount("exit"), 0);
  assert.equal(child.listenerCount("close"), 0);
});
