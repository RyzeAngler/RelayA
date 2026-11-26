const { execFile } = require("node:child_process");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");

const marketplaceName = "relaya-local";
const pluginId = `relaya@${marketplaceName}`;

function resolveCodexExecutable(environment, platform = process.platform) {
  const pathApi = platform === "win32" ? path.win32 : path;
  const pathKey = Object.keys(environment).find((key) => key.toLowerCase() === "path");
  const names = platform === "win32" ? ["codex.exe", "codex.cmd"] : ["codex"];
  const candidates = environment.RELAYA_CODEX_PATH
    ? [environment.RELAYA_CODEX_PATH]
    : String(environment[pathKey] || "").split(platform === "win32" ? ";" : ":")
      .filter(Boolean).flatMap((directory) => names.map((name) => pathApi.join(directory, name)));
  const entry = candidates.find((candidate) => {
    try {
      fs.accessSync(candidate, platform === "win32" ? fs.constants.F_OK : fs.constants.X_OK);
      return fs.statSync(candidate).isFile();
    } catch {
      return false;
    }
  });
  if (!entry) throw new Error("找不到 Codex CLI。请安装 Codex CLI，或在启动 RelayA 时用 RELAYA_CODEX_PATH 指定其绝对路径。");
  const actual = fs.realpathSync(entry);
  const header = Buffer.alloc(2);
  const descriptor = fs.openSync(actual, "r");
  try {
    fs.readSync(descriptor, header, 0, 2, 0);
  } finally {
    fs.closeSync(descriptor);
  }
  if (header.toString() !== "#!" && !actual.toLowerCase().endsWith(".cmd")) return actual;
  // Official npm shims and their native executable belong to the same installation.
  const triple = `${process.arch === "arm64" ? "aarch64" : "x86_64"}-${platform === "win32" ? "pc-windows-msvc" : platform === "darwin" ? "apple-darwin" : "unknown-linux-musl"}`;
  const packageName = `codex-${platform}-${process.arch}`;
  const packageRoots = [
    path.join(path.dirname(actual), ".."),
    path.join(path.dirname(actual), "node_modules", "@openai", "codex"),
  ];
  for (const packageRoot of packageRoots) {
    const vendorRoots = [
      path.join(packageRoot, "vendor"),
      path.join(packageRoot, "node_modules", "@openai", packageName, "vendor"),
      path.join(packageRoot, "..", packageName, "vendor"),
    ];
    for (const vendorRoot of vendorRoots) {
      for (const directory of ["bin", "codex"]) {
        const binary = path.join(vendorRoot, triple, directory, platform === "win32" ? "codex.exe" : "codex");
        if (fs.existsSync(binary)) return fs.realpathSync(binary);
      }
    }
  }
  if (platform === "win32" && actual.toLowerCase().endsWith(".cmd")) {
    throw new Error(`Codex 启动器 ${actual} 的同一安装内没有找到原生 codex.exe。请用 RELAYA_CODEX_PATH 指定该安装的 codex.exe。`);
  }
  return actual;
}

function createCodexRunner({ executable, environment, cwd = os.tmpdir() }) {
  return (args) => new Promise((resolve, reject) => {
    execFile(executable, args, {
      cwd,
      env: environment,
      encoding: "utf8",
      timeout: 30000,
      maxBuffer: 4 * 1024 * 1024,
      windowsHide: true,
    }, (error, stdout, stderr) => {
      if (error) {
        reject(new Error(`${executable}\n${args.join(" ")}\n${String(stderr || error.message).trim().slice(-4000)}`));
      } else {
        resolve(stdout);
      }
    });
  });
}

function isBundledRelayServer(server) {
  const transport = server.transport;
  const pluginRoot = transport?.env?.PLUGIN_ROOT;
  if (!pluginRoot || transport.cwd !== pluginRoot) return false;
  try {
    const manifest = JSON.parse(fs.readFileSync(path.join(pluginRoot, "plugin.json"), "utf8"));
    const bridge = path.join(pluginRoot, "bin", process.platform === "win32" ? "relay-mcp.exe" : "relay-mcp");
    return manifest.name === "relaya" && manifest.repository === "https://github.com/RyzeAngler/RelayA" && transport.command === bridge;
  } catch {
    return false;
  }
}

async function inspectCodexPlugin({ marketplaceRoot, run }) {
  const version = (await run(["--version"])).trim();
  const match = version.match(/codex-cli (\d+)\.(\d+)\.(\d+)/);
  if (!match || Number(match[1]) === 0 && Number(match[2]) < 154) {
    throw new Error(`当前 ${version}。RelayA 插件安装要求 Codex CLI 0.154.0 或更高版本。`);
  }
  const marker = JSON.parse(fs.readFileSync(path.join(marketplaceRoot, ".relaya-marketplace.json"), "utf8"));
  if (marker.owner !== "com.relaya.desktop" || marker.format !== 1) throw new Error("RelayA 插件包标识无效，请重新安装 RelayA。");
  const servers = JSON.parse(await run(["mcp", "list", "--json"]));
  const conflicts = servers.filter((server) => !isBundledRelayServer(server) &&
    (server.name === "relaya" || /(?:^|[\\/])relay-mcp(?:\.exe)?$/i.test(server.transport?.command || server.command || "")));
  if (conflicts.length) {
    const names = conflicts.map((server) => server.name);
    const removalCommands = names.map((name) => {
      const quoted = process.platform === "win32" ? name.replaceAll("'", "''") : name.replaceAll("'", "'\"'\"'");
      return `codex mcp remove '${quoted}'`;
    });
    throw new Error(`检测到独立 RelayA MCP 配置（${names.join(", ")}）。请先核对并移除这些旧注册，再点击安装。\n${removalCommands.join("\n")}\n请在同一 Codex 配置目录执行这些命令。`);
  }
  const catalogs = JSON.parse(await run(["plugin", "marketplace", "list", "--json"]));
  const existing = catalogs.marketplaces.find((catalog) => catalog.name === marketplaceName);
  if (existing && !fs.existsSync(existing.root)) {
    throw new Error(`旧 marketplace 目录已不可访问（${existing.root}）。请在同一 Codex 配置目录执行 codex plugin marketplace remove ${marketplaceName}，然后重新点击安装。`);
  }
  if (existing && fs.realpathSync(existing.root) !== fs.realpathSync(marketplaceRoot)) {
    let owned = false;
    try {
      const previous = JSON.parse(fs.readFileSync(path.join(existing.root, ".relaya-marketplace.json"), "utf8"));
      owned = previous.owner === "com.relaya.desktop" && previous.format === 1;
    } catch { /* Unknown marketplace sources require the user's own review. */ }
    if (!owned) throw new Error(`已有同名 marketplace ${marketplaceName}，来源 ${existing.root}。请核对来源，并用 codex plugin marketplace remove ${marketplaceName} 处理冲突后重试。`);
  }
  return { version };
}

async function installCodexPlugin({ marketplaceRoot, run }) {
  await inspectCodexPlugin({ marketplaceRoot, run });
  await run(["plugin", "marketplace", "add", marketplaceRoot, "--json"]);
  const result = JSON.parse(await run(["plugin", "add", pluginId, "--json"]));
  return result;
}

module.exports = { createCodexRunner, inspectCodexPlugin, installCodexPlugin, resolveCodexExecutable };
