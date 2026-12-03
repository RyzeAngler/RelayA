const { execFile } = require("node:child_process");
const { promisify } = require("node:util");
const execute = promisify(execFile);
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");

const shellEnvironmentTimeoutMs = 5000;

async function buildProviderEnvironment(environment = process.env, platform = process.platform, homeDirectory = os.homedir(), options = {}) {
  const pathKey = platform === "win32"
    ? Object.keys(environment).find((key) => key.toLowerCase() === "path") || "Path"
    : "PATH";
  const shellEnvironment = Object.prototype.hasOwnProperty.call(options, "shellEnvironment")
    ? options.shellEnvironment
    : options.resolveShellEnvironment === false
      ? {}
      : await resolveShellEnvironment(environment, platform, options);
  const result = mergeEnvironments(environment, shellEnvironment, pathKey);
  result[pathKey] = buildProviderPath({
    currentPath: result[pathKey] || "",
    environment: result,
    homeDirectory,
    platform,
  });
  return withoutManagementTokens(result);
}

async function resolveShellEnvironment(environment, platform, options = {}) {
  if (platform === "win32") {
    const command = environment.ComSpec || environment.COMSPEC || "cmd.exe";
    const result = await runShellEnvironment(options.execFile || execute, command, ["/d", "/s", "/c", "set"], environment, options);
    return result === null ? {} : parseEnvironmentOutput(result, platform);
  }

  const command = environment.SHELL || defaultUnixShell(platform);
  const result = await runShellEnvironment(options.execFile || execute, command, ["-ilc", "env -0"], environment, options);
  return result === null ? {} : parseEnvironmentOutput(result, platform);
}

function defaultUnixShell(platform) {
  if (platform === "darwin" || platform === "linux") {
    try {
      const shell = os.userInfo().shell;
      if (shell) return shell;
    } catch {
      // Use the POSIX shell when the platform cannot expose the login shell.
    }
  }
  return "/bin/sh";
}

async function runShellEnvironment(run, command, args, environment, options) {
  try {
    const result = await run(command, args, {
      env: withoutManagementTokens(environment), encoding: "utf8",
      timeout: options.shellEnvironmentTimeoutMs || shellEnvironmentTimeoutMs,
      maxBuffer: 1024 * 1024, windowsHide: true,
    });
    return result.stdout;
  } catch { return null; }
}

function withoutManagementTokens(environment) {
  return Object.fromEntries(Object.entries(environment).filter(([key]) =>
    !/^(?:VITE_)?SUXUAN_(?:.*_)?API_TOKEN$/i.test(key)));
}

function createProviderEnvironmentResolver(build = buildProviderEnvironment) {
  let pending;
  return async () => {
    if (!pending) pending = Promise.resolve().then(build).then(withoutManagementTokens).catch((error) => {
      pending = undefined;
      throw error;
    });
    return { ...await pending };
  };
}

function parseEnvironmentOutput(output, platform) {
  const entries = platform === "win32"
    ? String(output || "").split(/\r?\n/)
    : String(output || "").split("\0");
  const result = {};
  for (const entry of entries) {
    const match = entry.match(/(?:^|\r?\n)([A-Za-z_][A-Za-z0-9_]*)=/);
    if (!match) continue;
    const keyStart = match.index + match[0].length - match[1].length - 1;
    const equals = entry.indexOf("=", keyStart);
    result[match[1]] = entry.slice(equals + 1);
  }
  return result;
}

function mergeEnvironments(environment, shellEnvironment, pathKey) {
  const result = { ...environment };
  for (const [key, value] of Object.entries(shellEnvironment || {})) {
    if (key.toLowerCase() === "path") {
      for (const existingKey of Object.keys(result)) {
        if (existingKey.toLowerCase() === "path") delete result[existingKey];
      }
      result[pathKey] = value;
      continue;
    }
    result[key] = value;
  }
  return result;
}

function buildProviderPath({ currentPath, environment, homeDirectory, platform, fileSystem = fs }) {
  const candidates = providerPathCandidates({ environment, homeDirectory, platform, fileSystem });
  const delimiter = platform === "win32" ? ";" : ":";
  const entries = String(currentPath || "").split(delimiter).filter(Boolean);
  const seen = new Set();
  const inherited = entries.filter((entry) => {
    const normalized = path.normalize(entry);
    if (seen.has(normalized)) return false;
    seen.add(normalized);
    return true;
  });
  const discovered = candidates.filter((entry) => {
    const normalized = path.normalize(entry);
    if (seen.has(normalized) || !isDirectory(normalized, fileSystem)) return false;
    seen.add(normalized);
    return true;
  });
  return [...inherited, ...discovered]
    .join(delimiter);
}

function providerPathCandidates({ environment, homeDirectory, platform, fileSystem }) {
  const candidates = platform === "win32"
    ? [
        path.join(homeDirectory, ".local", "bin"),
        path.join(homeDirectory, "AppData", "Roaming", "npm"),
        path.join(homeDirectory, "AppData", "Local", "pnpm"),
        path.join(homeDirectory, "AppData", "Local", "Yarn", "bin"),
        path.join(homeDirectory, ".volta", "bin"),
        path.join(homeDirectory, ".cargo", "bin"),
        environment.APPDATA ? path.join(environment.APPDATA, "npm") : "",
        environment.LOCALAPPDATA ? path.join(environment.LOCALAPPDATA, "pnpm") : "",
        environment.NPM_CONFIG_PREFIX || "",
      ]
    : [
        path.join(homeDirectory, ".local", "bin"),
        path.join(homeDirectory, ".npm-global", "bin"),
        path.join(homeDirectory, ".volta", "bin"),
        path.join(homeDirectory, ".cargo", "bin"),
        path.join(homeDirectory, ".local", "share", "pnpm"),
        path.join(homeDirectory, "Library", "pnpm"),
        path.join(homeDirectory, ".yarn", "bin"),
        "/opt/homebrew/bin",
        "/usr/local/bin",
        environment.NPM_CONFIG_PREFIX ? path.join(environment.NPM_CONFIG_PREFIX, "bin") : "",
      ];

  if (platform !== "win32") {
    candidates.push(...nvmBinDirectories(homeDirectory, fileSystem));
  }
  return candidates.filter(Boolean);
}

function nvmBinDirectories(homeDirectory, fileSystem) {
  const root = path.join(homeDirectory, ".nvm", "versions", "node");
  let entries;
  try {
    entries = fileSystem.readdirSync(root, { withFileTypes: true });
  } catch {
    return [];
  }
  return entries
    .filter((entry) => entry.isDirectory())
    .sort((left, right) => right.name.localeCompare(left.name))
    .map((entry) => path.join(root, entry.name, "bin"));
}

function isDirectory(candidate, fileSystem) {
  try {
    return fileSystem.statSync(candidate).isDirectory();
  } catch {
    return false;
  }
}

module.exports = { createProviderEnvironmentResolver, withoutManagementTokens, buildProviderEnvironment, buildProviderPath, parseEnvironmentOutput, resolveShellEnvironment };
