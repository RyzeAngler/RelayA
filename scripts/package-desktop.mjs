import { mkdirSync, rmSync, existsSync } from "node:fs";
import { execFileSync } from "node:child_process";
import { resolve, join } from "node:path";
import { platform as hostPlatform } from "node:process";
import { packageCodexPlugin } from "./package-codex-plugin.mjs";

const root = resolve(import.meta.dirname, "..");
const frontendDir = join(root, "src", "frontend");
const desktopDir = join(root, "desktop");
const resourceRoot = join(desktopDir, "resources");
const hubResourceDir = join(resourceRoot, "relay-hub");
const mcpResourceDir = join(resourceRoot, "relay-mcp");

function option(name, fallback) {
  const index = process.argv.indexOf(name);
  return index === -1 ? fallback : process.argv[index + 1];
}

function run(command, args, options = {}) {
  const isWindowsCommandScript = hostPlatform === "win32" && command.toLowerCase().endsWith(".cmd");
  execFileSync(command, args, { cwd: root, stdio: "inherit", shell: isWindowsCommandScript, ...options });
}

function npmCommand() {
  return hostPlatform === "win32" ? "npm.cmd" : "npm";
}

function printHelp() {
  console.log("Usage: npm run package -- --platform mac|windows --arch arm64,x64 [--format dmg|nsis|portable|dir]");
}

if (process.argv.includes("--help")) {
  printHelp();
  process.exit(0);
}

const requestedPlatform = option("--platform", hostPlatform === "win32" ? "windows" : "mac");
const platform = requestedPlatform === "darwin" ? "mac" : requestedPlatform === "win32" ? "windows" : requestedPlatform;
const defaultArch = platform === "mac" ? "arm64,x64" : "x64";
const arches = (option("--arch", defaultArch) || "").split(",").map((value) => value.trim()).filter(Boolean);

const targets = {
  mac: { goos: "darwin", builderFlag: "--mac", extension: "", allowed: ["arm64", "x64"], formats: ["dmg", "dir"] },
  windows: { goos: "windows", builderFlag: "--win", extension: ".exe", allowed: ["x64", "arm64"], formats: ["nsis", "portable", "dir"] },
};
const target = targets[platform];
const format = option("--format", platform === "mac" ? "dmg" : "nsis");
if (!target || !target.formats.includes(format) || arches.some((arch) => !target.allowed.includes(arch))) {
  printHelp();
  process.exit(1);
}

const npm = npmCommand();
run(npm, ["--prefix", frontendDir, "run", "build"], {
  env: { ...process.env, RELAYA_DESKTOP_BUILD: "1" },
});

for (const arch of arches) {
  rmSync(hubResourceDir, { recursive: true, force: true });
  rmSync(mcpResourceDir, { recursive: true, force: true });
  mkdirSync(hubResourceDir, { recursive: true });
  mkdirSync(mcpResourceDir, { recursive: true });
  const env = { ...process.env, GOOS: target.goos, GOARCH: arch === "x64" ? "amd64" : arch, CGO_ENABLED: "0" };
  const hubOutput = join(hubResourceDir, `relay-hub${target.extension}`);
  const mcpOutput = join(mcpResourceDir, `relay-mcp${target.extension}`);
  run("go", ["build", "-trimpath", "-ldflags=-s -w", "-o", hubOutput, "./src/backend/cmd/relay-hub"], { env });
  run("go", ["build", "-trimpath", "-ldflags=-s -w", "-o", mcpOutput, "./src/backend/cmd/relay-mcp"], { env });
  if (!existsSync(hubOutput)) throw new Error(`Go 构建没有生成 ${hubOutput}`);
  if (!existsSync(mcpOutput)) throw new Error(`Go 构建没有生成 ${mcpOutput}`);

  packageCodexPlugin({ platform, arch, outputDir: join(resourceRoot, "codex-plugin"), bridgePath: mcpOutput });

  const builder = join(desktopDir, "node_modules", ".bin", hostPlatform === "win32" ? "electron-builder.cmd" : "electron-builder");
  run(builder, [target.builderFlag, format, `--${arch}`], { cwd: desktopDir });
}
