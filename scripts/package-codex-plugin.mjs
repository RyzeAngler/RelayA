import { cpSync, existsSync, mkdirSync, readFileSync, rmSync, writeFileSync, chmodSync } from "node:fs";
import { execFileSync } from "node:child_process";
import { join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const root = resolve(import.meta.dirname, "..");
const source = join(root, "plugins", "suxuan-codex");
const platforms = { mac: "darwin", windows: "windows", linux: "linux" };

export function packageCodexPlugin({ platform, arch, outputDir, bridgePath, ipc }) {
  const goos = platforms[platform];
  if (!goos || !["arm64", "x64"].includes(arch)) throw new Error("Unsupported plugin platform or architecture");
  const output = resolve(outputDir);
  if (output === root || output === source) throw new Error("Invalid plugin output directory");
  const pluginDir = join(output, "plugins", "suxuan");
  if (existsSync(pluginDir)) {
    const marker = JSON.parse(readFileSync(join(output, ".suxuan-marketplace.json"), "utf8"));
    if (marker.owner !== "com.suxuan.desktop" || marker.format !== 1) throw new Error("Refusing to replace an unknown plugin directory");
  }
  // Only replace the generated plugin subtree, leaving other marketplace files intact.
  rmSync(pluginDir, { recursive: true, force: true });
  mkdirSync(join(pluginDir, "bin"), { recursive: true });
  for (const file of ["plugin.json", "mcp.json", "skills"]) cpSync(join(source, file), join(pluginDir, file), { recursive: true });
  cpSync(join(root, "LICENSE"), join(pluginDir, "LICENSE"));
  const extension = goos === "windows" ? ".exe" : "";
  const binary = join(pluginDir, "bin", `suxuan-mcp${extension}`);
  if (bridgePath) {
    cpSync(resolve(bridgePath), binary);
  } else {
    execFileSync(process.env.GO || "go", ["build", "-trimpath", "-ldflags=-s -w", "-o", binary, "./src/backend/cmd/suxuan-mcp"], {
      cwd: root,
      stdio: "inherit",
      env: { ...process.env, GOOS: goos, GOARCH: arch === "x64" ? "amd64" : arch, CGO_ENABLED: "0" },
    });
  }
  if (goos !== "windows") chmodSync(binary, 0o755);
  const mcp = JSON.parse(readFileSync(join(pluginDir, "mcp.json"), "utf8"));
  mcp.mcpServers.suxuan.command = `./bin/suxuan-mcp${extension}`;
  if (ipc) mcp.mcpServers.suxuan.args = ["-ipc", ipc];
  writeFileSync(join(pluginDir, "mcp.json"), JSON.stringify(mcp, null, 2) + "\n");
  const catalogDir = join(output, ".agents", "plugins");
  mkdirSync(catalogDir, { recursive: true });
  writeFileSync(join(catalogDir, "marketplace.json"), JSON.stringify({
    name: "suxuan-local",
    interface: { displayName: "Suxuan Local" },
    plugins: [{
      name: "suxuan",
      source: { source: "local", path: "./plugins/suxuan" },
      policy: { installation: "AVAILABLE", authentication: "ON_INSTALL" },
      category: "Productivity",
    }],
  }, null, 2) + "\n");
  writeFileSync(join(output, ".suxuan-marketplace.json"), JSON.stringify({ owner: "com.suxuan.desktop", format: 1 }) + "\n");
  return output;
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const args = process.argv.slice(2);
  function option(name, fallback) {
    const index = args.indexOf(name);
    if (index < 0) return fallback;
    if (!args[index + 1] || args[index + 1].startsWith("--")) throw new Error(`${name} requires a value`);
    return args[index + 1];
  }
  if (args.includes("--help")) {
    console.log("Usage: node scripts/package-codex-plugin.mjs --platform mac|windows|linux --arch arm64,x64 [--output DIRECTORY] [--ipc ENDPOINT]");
  } else {
    const platform = option("--platform", process.platform === "darwin" ? "mac" : process.platform === "win32" ? "windows" : "linux");
    for (const arch of option("--arch", process.arch).split(",")) {
      const outputDir = join(resolve(option("--output", join(root, "release", "codex-plugin"))), `${platform}-${arch}`);
      console.log(packageCodexPlugin({ platform, arch, outputDir, ipc: option("--ipc") }));
    }
  }
}
