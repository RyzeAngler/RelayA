import assert from "node:assert/strict";
import { existsSync, mkdtempSync, mkdirSync, readFileSync, rmSync, statSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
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
  assert.throws(() => packageCodexPlugin({ platform: "mac", arch: "arm64", outputDir: root }), /ENOENT/);
  assert.equal(readFileSync(join(existing, "keep.txt"), "utf8"), "unrelated content");
});
