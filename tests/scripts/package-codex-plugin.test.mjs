import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { spawnSync } from "node:child_process";
import { existsSync, mkdtempSync, mkdirSync, readFileSync, renameSync, rmSync, statSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import test from "node:test";
import { packageCodexPlugin } from "../../scripts/package-codex-plugin.mjs";

test("packages macOS and Windows native bridges with relative commands and hidden marketplace metadata", (t) => {
  const root = mkdtempSync(join(tmpdir(), "Suxuan package test "));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const bridge = join(root, "input bridge");
  writeFileSync(bridge, "bridge fixture");
  for (const platform of ["mac", "windows"]) {
    const outputDir = join(root, platform);
    packageCodexPlugin({ platform, arch: "arm64", outputDir, bridgePath: bridge, ipc: "endpoint with spaces" });
    const pluginDir = join(outputDir, "plugins", "suxuan");
    const mcp = JSON.parse(readFileSync(join(pluginDir, "mcp.json"), "utf8")).mcpServers.suxuan;
    assert.equal(mcp.command, platform === "mac" ? "./bin/suxuan-mcp" : "./bin/suxuan-mcp.exe");
    assert.deepEqual(mcp.args, ["-ipc", "endpoint with spaces"]);
    const binary = join(pluginDir, "bin", platform === "mac" ? "suxuan-mcp" : "suxuan-mcp.exe");
    assert.equal(readFileSync(binary, "utf8"), "bridge fixture");
    if (platform === "mac" && process.platform !== "win32") assert.equal(statSync(binary).mode & 0o111, 0o111);
    const catalog = JSON.parse(readFileSync(join(outputDir, ".agents", "plugins", "marketplace.json"), "utf8"));
    assert.equal(catalog.plugins[0].source.path, "./plugins/suxuan");
    assert.ok(existsSync(join(pluginDir, "skills", "suxuan", "SKILL.md")));
    assert.ok(existsSync(join(outputDir, ".suxuan-marketplace.json")));
    packageCodexPlugin({ platform, arch: "arm64", outputDir, bridgePath: bridge });
    assert.deepEqual(JSON.parse(readFileSync(join(pluginDir, "mcp.json"), "utf8")).mcpServers.suxuan.args, []);
  }
});

test("refuses to replace a plugin subtree without a Suxuan ownership marker", (t) => {
  const root = mkdtempSync(join(tmpdir(), "Suxuan unknown output "));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const existing = join(root, "plugins", "suxuan");
  mkdirSync(existing, { recursive: true });
  writeFileSync(join(existing, "keep.txt"), "unrelated content");
  assert.throws(() => packageCodexPlugin({ platform: "mac", arch: "arm64", outputDir: root }), /unowned marketplace or plugin/);
  assert.equal(readFileSync(join(existing, "keep.txt"), "utf8"), "unrelated content");
});

function packageFixture(t) {
  const root = mkdtempSync(join(tmpdir(), "Suxuan package publish "));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const output = join(root, "marketplace");
  const bridge = join(root, "bridge");
  writeFileSync(bridge, "first build");
  return {
    output, bridge,
    pack: (bridgePath = bridge) => packageCodexPlugin({ platform: "mac", arch: "arm64", outputDir: output, bridgePath }),
    catalog: join(output, ".agents", "plugins", "marketplace.json"),
    binary: join(output, "plugins", "suxuan", "bin", "suxuan-mcp"),
  };
}

test("first build can be retried after the bridge copy fails", (t) => {
  const { output, pack, catalog, binary } = packageFixture(t);
  assert.throws(() => pack(join(output, "missing bridge")), { code: "ENOENT" });
  assert.equal(existsSync(catalog), false);
  assert.equal(existsSync(join(output, ".suxuan-marketplace.json")), false);
  assert.equal(existsSync(join(output, "plugins", "suxuan")), false);
  pack();
  assert.equal(readFileSync(binary, "utf8"), "first build");
});

test("failed rebuild preserves the last plugin and successful rebuild preserves other marketplace entries", (t) => {
  const { output, bridge, pack, catalog, binary } = packageFixture(t);
  pack();
  const other = join(output, "plugins", "other");
  mkdirSync(other);
  writeFileSync(join(other, "README.md"), "other plugin");
  const metadata = JSON.parse(readFileSync(catalog, "utf8"));
  metadata.plugins.push({ name: "other", source: { source: "local", path: "./plugins/other" } });
  const bytes = JSON.stringify(metadata);
  writeFileSync(catalog, bytes);
  assert.throws(() => pack(join(output, "missing bridge")), { code: "ENOENT" });
  assert.equal(readFileSync(binary, "utf8"), "first build");
  writeFileSync(bridge, "second build");
  pack();
  assert.equal(readFileSync(binary, "utf8"), "second build");
  assert.equal(readFileSync(catalog, "utf8"), bytes);
  assert.equal(readFileSync(join(other, "README.md"), "utf8"), "other plugin");
});

test("existing marketplace index without Suxuan ownership is preserved", (t) => {
  const { pack, catalog, output } = packageFixture(t);
  mkdirSync(join(output, ".agents", "plugins"), { recursive: true });
  const previous = '{"name":"other-local","plugins":[]}';
  writeFileSync(catalog, previous);
  assert.throws(() => pack(), /unowned marketplace/);
  assert.equal(readFileSync(catalog, "utf8"), previous);
  assert.equal(existsSync(join(output, "plugins", "suxuan")), false);
});

test("installer honors --codex even when PATH has no Codex installation", (t) => {
  const { output } = packageFixture(t);
  // Node is a real executable with a recognisable version. Its version reaches
  // the installer's Codex-specific validation before any configuration change.
  const result = spawnSync(process.execPath, [resolve("scripts/install-codex-plugin.mjs"),
    "--marketplace", output, "--codex", process.execPath], {
    env: { ...process.env, PATH: "", SUXUAN_CODEX_PATH: join(output, "wrong default") },
    encoding: "utf8",
  });
  assert.equal(result.status, 1);
  assert.ok(result.stderr.includes(`当前 ${process.version}。`), result.stderr);
});

test("a competing publication keeps its lock and active plugin", (t) => {
  const { output, pack, bridge, binary } = packageFixture(t);
  pack();
  const lock = join(output, ".suxuan-publish");
  const owner = join(lock, `publisher-${process.pid}-${randomUUID()}`);
  mkdirSync(lock);
  writeFileSync(owner, "");
  writeFileSync(bridge, "contending build");
  assert.throws(() => pack(), /being published by process/);
  assert.equal(readFileSync(binary, "utf8"), "first build");
  assert.ok(existsSync(owner));
});

test("a new publisher can finish after an interrupted plugin replacement", (t) => {
  const { output, pack, bridge, binary } = packageFixture(t);
  pack();
  const exited = spawnSync(process.execPath, ["-e", ""], { encoding:"utf8" });
  assert.equal(exited.status, 0);
  const lock = join(output, ".suxuan-publish");
  mkdirSync(lock);
  writeFileSync(join(lock, `publisher-${exited.pid}-${randomUUID()}`), "");
  renameSync(join(output, "plugins", "suxuan"), join(lock, "previous"));
  writeFileSync(bridge, "recovered build");
  pack();
  assert.equal(readFileSync(binary, "utf8"), "recovered build");
  assert.equal(existsSync(lock), false);
});
