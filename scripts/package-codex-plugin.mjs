import { chmodSync, cpSync, lstatSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, renameSync, rmSync, writeFileSync } from "node:fs";
import { randomUUID } from "node:crypto";
import { execFileSync } from "node:child_process";
import { join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const root = resolve(import.meta.dirname, "..");
const source = join(root, "plugins", "suxuan-codex");
const platforms = { mac: "darwin", windows: "windows", linux: "linux" };

const markerName = ".suxuan-marketplace.json";
const catalogPath = join(".agents", "plugins", "marketplace.json");
const pluginPath = join("plugins", "suxuan");
const owner = { owner: "com.suxuan.desktop", format: 1 };
const marketplace = {
  name: "suxuan-local",
  interface: { displayName: "Suxuan Local" },
  plugins: [{
    name: "suxuan",
    source: { source: "local", path: "./plugins/suxuan" },
    policy: { installation: "AVAILABLE", authentication: "ON_INSTALL" },
    category: "Productivity",
  }],
};

function existingEntry(output, name, type) {
  const info = lstatSync(join(output, name), { throwIfNoEntry: false });
  if (info && !(type === "directory" ? info.isDirectory() : info.isFile())) {
    throw new Error(`Unexpected filesystem entry at ${join(output, name)}`);
  }
  return Boolean(info);
}

function inspectMarketplace(output) {
  // Only walk real directories inside the destination, including on a first build.
  for (const dir of ["plugins", ".agents", join(".agents", "plugins")]) {
    existingEntry(output, dir, "directory");
  }
  const hasPlugin = existingEntry(output, pluginPath, "directory");
  const hasCatalog = existingEntry(output, catalogPath, "file");
  const hasOwner = existingEntry(output, markerName, "file");
  if (hasOwner) {
    const marker = JSON.parse(readFileSync(join(output, markerName), "utf8"));
    if (marker.owner !== owner.owner || marker.format !== owner.format) throw new Error("Unknown marketplace owner");
  } else if (hasPlugin || hasCatalog) {
    throw new Error("Refusing to replace an unowned marketplace or plugin");
  }
  if (hasCatalog) {
    const catalog = JSON.parse(readFileSync(join(output, catalogPath), "utf8"));
    const entries = catalog.plugins?.filter((plugin) => plugin.name === "suxuan");
    if (catalog.name !== marketplace.name || entries?.length !== 1 ||
        entries[0].source?.source !== "local" || entries[0].source?.path !== "./plugins/suxuan") {
      throw new Error("Existing marketplace does not reference the packaged Suxuan plugin");
    }
  }
  return { hasOwner, hasCatalog, hasPlugin };
}

function buildPlugin(pluginDir, goos, arch, bridgePath, ipc) {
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
}

// The lock is a nonempty directory installed by rename. Its unique owner name
// lets exactly one contender take over if the publishing process has exited.
function acquirePublisher(output, stage) {
  const lock = join(output, ".suxuan-publish");
  const candidate = join(stage, "lock");
  const ownerName = `publisher-${process.pid}-${randomUUID()}`;
  mkdirSync(candidate);
  writeFileSync(join(candidate, ownerName), "");
  try {
    renameSync(candidate, lock);
  } catch (error) {
    if (!["ENOTEMPTY", "EEXIST", "EPERM"].includes(error.code)) throw error;
    existingEntry(output, ".suxuan-publish", "directory");
    const previous = readdirSync(lock).find(name => /^publisher-[1-9][0-9]*-[0-9a-f-]{36}$/.test(name));
    if (!previous) throw new Error(`Unrecognized publication directory: ${lock}`);
    const pid = Number(previous.split("-")[1]);
    try {
      process.kill(pid, 0);
      throw new Error(`Marketplace is being published by process ${pid}`);
    } catch (probeError) {
      if (probeError.code !== "ESRCH") throw probeError;
    }
    // If a different publisher already reclaimed this lock, the old name is gone.
    renameSync(join(lock, previous), join(lock, ownerName));
  }
  return lock;
}

function publishPackage(output, stage, lock, previous) {
  const plugin = join(output, pluginPath);
  const backup = join(lock, "previous");
  const createdMetadata = [];
  let movedPrevious = false;
  try {
    // Move each complete JSON file into place once. Preserve an existing catalog
    // verbatim, including other entries and publisher-specific metadata.
    for (const [name, alreadyPresent, value] of [
      [markerName, previous.hasOwner, owner], [catalogPath, previous.hasCatalog, marketplace],
    ]) {
      if (alreadyPresent) continue;
      const ready = join(stage, "metadata.json");
      writeFileSync(ready, JSON.stringify(value, null, 2) + "\n", { flag: "wx" });
      renameSync(ready, join(output, name));
      createdMetadata.push(join(output, name));
    }
    if (previous.hasPlugin) {
      renameSync(plugin, backup);
      movedPrevious = true;
    }
    renameSync(join(stage, "plugin"), plugin);
  } catch (error) {
    if (movedPrevious) renameSync(backup, plugin);
    for (const file of createdMetadata) rmSync(file);
    throw error;
  }
}

export function packageCodexPlugin({ platform, arch, outputDir, bridgePath, ipc }) {
  const goos = Object.hasOwn(platforms, platform) && platforms[platform];
  if (!goos || !["arm64", "x64"].includes(arch)) throw new Error("Unsupported plugin platform or architecture");
  const output = resolve(outputDir);
  if (output === root || output === source) throw new Error("Invalid plugin output directory");
  mkdirSync(output, { recursive: true });
  inspectMarketplace(output);
  const stage = mkdtempSync(join(output, ".suxuan-build-"));
  try {
    buildPlugin(join(stage, "plugin"), goos, arch, bridgePath, ipc);
    const lock = acquirePublisher(output, stage);
    try {
      // An interrupted replacement may have moved the old plugin aside just
      // before it published the new one. Restore it before inspecting ownership.
      const backup = join(lock, "previous");
      if (existingEntry(lock, "previous", "directory")) {
        if (existingEntry(output, pluginPath, "directory")) rmSync(backup, { recursive: true });
        else renameSync(backup, join(output, pluginPath));
      }
      const previous = inspectMarketplace(output);
      mkdirSync(join(output, "plugins"), { recursive: true });
      mkdirSync(join(output, ".agents", "plugins"), { recursive: true });
      publishPackage(output, stage, lock, previous);
    } finally {
      // Detach the entire lock before deleting it. No ownerless lock can be
      // exposed by a process that exits while clearing its staging files.
      if (!existingEntry(lock, "previous", "directory") || existingEntry(output, pluginPath, "directory")) {
        renameSync(lock, join(stage, "released"));
      }
    }
  } finally {
    rmSync(stage, { recursive: true, force: true });
  }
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
