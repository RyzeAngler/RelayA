const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const http = require("node:http");
const os = require("node:os");
const path = require("node:path");
const { test } = require("node:test");
const { createUiServer } = require("../../desktop/ui-server.cjs");

function request(port, requestPath, { method = "GET", host = `127.0.0.1:${port}` } = {}) {
  return new Promise((resolve, reject) => {
    const req = http.request({ host: "127.0.0.1", port, path: requestPath, method, headers: { Host: host } }, (response) => {
      let body = "";
      response.on("data", (chunk) => { body += chunk; });
      response.on("end", () => resolve({ status: response.statusCode, headers: response.headers, body }));
    });
    req.on("error", reject);
    req.end();
  });
}

test("UI host serves exact assets and HEAD only on its loopback Host", async (t) => {
  const directory = await fs.mkdtemp(path.join(os.tmpdir(), "suxuan-ui-"));
  const root = path.join(directory, "frontend");
  await fs.mkdir(root);
  await fs.writeFile(path.join(root, "index.html"), "<main>Suxuan</main>");
  await fs.writeFile(path.join(directory, "secret.txt"), "secret");
  await fs.symlink(path.join(directory, "secret.txt"), path.join(root, "escape.txt"));
  const server = createUiServer({ rootDirectory: root });
  t.after(async () => { await server.stop(); await fs.rm(directory, { recursive: true, force: true }); });
  const { port, origin } = await server.start();
  assert.equal(origin, `http://127.0.0.1:${port}`);
  const index = await request(port, "/");
  assert.equal(index.status, 200);
  assert.equal(index.body, "<main>Suxuan</main>");
  assert.match(index.headers["content-security-policy"], /script-src 'self'/);
  assert.match(index.headers["content-security-policy"], /img-src 'self' data: blob:/);
  assert.equal(index.headers["x-content-type-options"], "nosniff");
  const head = await request(port, "/", { method: "HEAD" });
  assert.equal(head.status, 200);
  assert.equal(head.body, "");
  assert.equal(Number(head.headers["content-length"]), Buffer.byteLength(index.body));
  for (const target of ["/../secret.txt", "/%2e%2e/secret.txt", "/%2e%2e%2fsecret.txt", "/escape.txt", "/..%5csecret.txt"]) {
    assert.equal((await request(port, target)).status, 403, target);
  }
  assert.equal((await request(port, "/%zz")).status, 400);
  assert.equal((await request(port, "/missing.js")).status, 404);
  assert.equal((await request(port, "/", { method: "POST" })).status, 405);
  assert.equal((await request(port, "/", { host: "attacker.invalid" })).status, 403);
});

test("UI shutdown closes persistent connections and permits a clean restart", async (t) => {
  const net = require("node:net");
  const directory = await fs.mkdtemp(path.join(os.tmpdir(), "suxuan-ui-close-"));
  await fs.writeFile(path.join(directory, "index.html"), "fixture");
  const server = createUiServer({ rootDirectory: directory });
  t.after(async () => { await server.stop(); await fs.rm(directory, { recursive: true, force: true }); });
  const { port } = await server.start();
  const socket = net.connect(port, "127.0.0.1");
  socket.on("error", () => {});
  await new Promise((resolve) => socket.once("connect", resolve));
  const closed = new Promise((resolve) => socket.once("close", resolve));
  await server.stop();
  await closed;
  assert.equal(socket.destroyed, true);
  const restarted = await server.start();
  assert.equal((await request(restarted.port, "/")).status, 200);
});

test("UI start is singleflight and shutdown joins an in-progress start", async (t) => {
  const directory = await fs.mkdtemp(path.join(os.tmpdir(), "suxuan-ui-start-"));
  await fs.writeFile(path.join(directory, "index.html"), "fixture");
  const server = createUiServer({ rootDirectory: directory });
  t.after(async () => { await server.stop(); await fs.rm(directory, { recursive: true, force: true }); });
  const left = server.start();
  const right = server.start();
  const stopped = server.stop();
  assert.equal(left, right);
  const address = await left;
  await stopped;
  await assert.rejects(request(address.port, "/"), /ECONNREFUSED|ECONNRESET|socket hang up/);
});
