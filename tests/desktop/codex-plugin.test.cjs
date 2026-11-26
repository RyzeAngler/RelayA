const assert = require("node:assert/strict");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const test = require("node:test");
const { createCodexRunner, installCodexPlugin, resolveCodexExecutable } = require("../../desktop/codex-plugin.cjs");

function fixture(t, { servers = [], catalogs = [] } = {}) {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "RelayA plugin test "));
  t.after(() => fs.rmSync(root, { recursive: true, force: true }));
  fs.writeFileSync(path.join(root, ".relaya-marketplace.json"), JSON.stringify({ owner: "com.relaya.desktop", format: 1 }));
  const calls = [];
  const run = async (args) => {
    calls.push(args);
    if (args[0] === "--version") return "codex-cli 0.154.0\n";
    if (args[0] === "mcp") return JSON.stringify(servers);
    if (args[2] === "list") return JSON.stringify({ marketplaces: catalogs });
    return JSON.stringify({ enabled: true });
  };
  return { root, calls, run };
}

test("installs and enables the plugin through official commands with a spaced path", async (t) => {
  const { root, calls, run } = fixture(t);
  assert.deepEqual(await installCodexPlugin({ marketplaceRoot: root, run }), { enabled: true });
  assert.deepEqual(calls.slice(-2), [
    ["plugin", "marketplace", "add", root, "--json"],
    ["plugin", "add", "relaya@relaya-local", "--json"],
  ]);
});

test("blocks old standalone MCP entries before changing plugin configuration", async (t) => {
  for (const server of [
    { name: "relaya", transport: { command: "/unrelated" } },
    { name: "old-relay", transport: { command: "C:\\Program Files\\RelayA\\relay-mcp.exe" } },
  ]) {
    const { root, calls, run } = fixture(t, { servers: [server] });
    await assert.rejects(installCodexPlugin({ marketplaceRoot: root, run }), /独立 RelayA MCP/);
    assert.ok(calls.every((args) => !args.includes("add")));
  }
});

test("refuses an unknown marketplace with the same name", async (t) => {
  const { root, calls, run } = fixture(t, { catalogs: [{ name: "relaya-local", root: os.tmpdir() }] });
  await assert.rejects(installCodexPlugin({ marketplaceRoot: root, run }), /同名 marketplace/);
  assert.ok(calls.every((args) => !args.includes("add")));
});

test("supports repeat installation and relocation of an owned marketplace", async (t) => {
  const previous = fixture(t).root;
  const { root, calls, run } = fixture(t, { catalogs: [{ name: "relaya-local", root: previous }] });
  await installCodexPlugin({ marketplaceRoot: root, run });
  assert.equal(calls.at(-1)[2], "relaya@relaya-local");
});

test("recognizes the existing plugin bridge when checking legacy MCP conflicts", async (t) => {
  const pluginRoot = fixture(t).root;
  fs.writeFileSync(path.join(pluginRoot, "plugin.json"), JSON.stringify({ name: "relaya", repository: "https://github.com/RyzeAngler/RelayA" }));
  const { root, calls, run } = fixture(t, { servers: [{
    name: "relaya", transport: {
      command: path.join(pluginRoot, "bin", process.platform === "win32" ? "relay-mcp.exe" : "relay-mcp"),
      cwd: pluginRoot,
      env: { PLUGIN_ROOT: pluginRoot },
    },
  }] });
  await installCodexPlugin({ marketplaceRoot: root, run });
  assert.ok(calls.some((args) => args.includes("add")));
});

test("passes CODEX_HOME and command arguments without shell interpretation", async (t) => {
  const { root } = fixture(t);
  const runner = createCodexRunner({ executable: process.execPath, environment: { ...process.env, CODEX_HOME: root }, cwd: root });
  const output = await runner(["-e", "console.log(JSON.stringify([process.env.CODEX_HOME, process.argv[1]]))", "space & $literal"]);
  assert.deepEqual(JSON.parse(output), [root, "space & $literal"]);
});

test("selects the explicit Codex installation before PATH candidates", (t) => {
  const { root } = fixture(t);
  const explicit = path.join(root, "codex");
  fs.writeFileSync(explicit, "#!/bin/sh\nexit 0\n", { mode: 0o755 });
  assert.equal(resolveCodexExecutable({ RELAYA_CODEX_PATH: explicit, PATH: "/unknown" }), fs.realpathSync(explicit));
  assert.throws(() => resolveCodexExecutable({ PATH: "/unknown" }), /找不到 Codex CLI/);
});

test("keeps an explicit native binary and resolves both official npm vendor layouts", (t) => {
  const { root } = fixture(t);
  const explicit = path.join(root, "selected-codex");
  fs.writeFileSync(explicit, "native executable", { mode: 0o755 });
  assert.equal(resolveCodexExecutable({ RELAYA_CODEX_PATH: explicit }), fs.realpathSync(explicit));
  if (process.platform === "win32") return;
  const triple = `${process.arch === "arm64" ? "aarch64" : "x86_64"}-${process.platform === "darwin" ? "apple-darwin" : "unknown-linux-musl"}`;
  for (const directory of ["bin", "codex"]) {
    const packageRoot = path.join(root, directory, "codex-package");
    const entry = path.join(packageRoot, "bin", "codex.js");
    const binary = path.join(packageRoot, "vendor", triple, directory, "codex");
    fs.mkdirSync(path.dirname(entry), { recursive: true });
    fs.mkdirSync(path.dirname(binary), { recursive: true });
    fs.writeFileSync(entry, "#!/usr/bin/env node\n", { mode: 0o755 });
    fs.writeFileSync(binary, "native executable", { mode: 0o755 });
    assert.equal(resolveCodexExecutable({ RELAYA_CODEX_PATH: entry }), fs.realpathSync(binary));
  }
});

test("provides a recovery command for a removed marketplace directory", async (t) => {
  const { root, calls, run } = fixture(t, { catalogs: [{ name: "relaya-local", root: path.join(os.tmpdir(), "missing-relaya-marketplace") }] });
  await assert.rejects(installCodexPlugin({ marketplaceRoot: root, run }), /codex plugin marketplace remove relaya-local/);
  assert.ok(calls.every((args) => !args.includes("add")));
});
