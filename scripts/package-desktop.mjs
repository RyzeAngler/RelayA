import { mkdirSync, rmSync, existsSync } from "node:fs";
import { execFileSync } from "node:child_process";
import { resolve, join, win32 } from "node:path";
import { fileURLToPath } from "node:url";
import { packageCodexPlugin } from "./package-codex-plugin.mjs";

const root = resolve(import.meta.dirname, "..");
const targets = {
  mac: { goos: "darwin", builderFlag: "--mac", extension: "", allowed: ["arm64", "x64"], formats: ["dmg", "dir"] },
  windows: { goos: "windows", builderFlag: "--win", extension: ".exe", allowed: ["x64", "arm64"], formats: ["nsis", "portable", "dir"] },
};

export function packageOptions(argv, host = process.platform) {
  function option(name, fallback) {
    const index = argv.findIndex((value) => value === name || value.startsWith(`${name}=`));
    if (index === -1) return fallback;
    const value = argv[index] === name ? argv[index + 1] : argv[index].slice(name.length + 1);
    if (!value?.trim() || value.startsWith("--")) throw new Error(`${name} requires a non-empty value`);
    return value;
  }
  const requested = option("--platform", host === "win32" ? "windows" : "mac");
  const platform = requested === "darwin" ? "mac" : requested === "win32" ? "windows" : requested;
  const arches = option("--arch", platform === "mac" ? "arm64,x64" : "x64").split(",").map((value) => value.trim());
  const target = targets[platform];
  const format = option("--format", platform === "mac" ? "dmg" : "nsis");
  if (!target || !target.formats.includes(format) || !arches.length || arches.some((arch) => !target.allowed.includes(arch))) {
    throw new Error("Unsupported package platform, architecture or format");
  }
  return { platform, arches, target, format };
}

function quoteCommandArgument(value) {
  // Windows paths cannot contain quotes; reject expansion syntax instead of
  // allowing cmd.exe to substitute environment variables into a build command.
  if (/[\0\r\n"%]/.test(value)) throw new Error("Unsupported character in Windows command argument");
  return `"${value.replace(/(\\+)$/, "$1$1")}"`;
}

export function commandInvocation(command, args, host = process.platform, environment = process.env) {
  if (host !== "win32" || !/\.(cmd|bat)$/i.test(command)) return { command, args, options: { shell: false } };
  const line = [command, ...args].map(quoteCommandArgument).join(" ");
  return { command: environment.ComSpec || environment.COMSPEC || "cmd.exe",
    args: ["/d", "/s", "/v:off", "/c", `"${line}"`],
    options: { shell: false, windowsVerbatimArguments: true } };
}

export function packageDesktop({ argv = process.argv.slice(2), environment = process.env, host = process.platform,
  rootDirectory = root, execute = execFileSync, packagePlugin = packageCodexPlugin } = {}) {
  const { platform, arches, target, format } = packageOptions(argv, host);
  const frontendDir = join(rootDirectory, "src", "frontend");
  const desktopDir = join(rootDirectory, "desktop");
  const resources = join(desktopDir, "resources");
  function run(command, args, options = {}) {
    const invocation = commandInvocation(command, args, host, options.env || environment);
    execute(invocation.command, invocation.args, { cwd: rootDirectory, stdio: "inherit", ...options, ...invocation.options });
  }
  const frontendBuild = ["--prefix", frontendDir, "run", "build"];
  const frontendBuildOptions = { env: { ...environment, SUXUAN_DESKTOP_BUILD: "1" } };
  if (host === "win32") {
    // Run npm's JavaScript entry point so cmd.exe never resolves a bare npm.cmd.
    const npmCli = environment.npm_execpath ||
      win32.join(win32.dirname(process.execPath), "node_modules", "npm", "bin", "npm-cli.js");
    run(process.execPath, [npmCli, ...frontendBuild], frontendBuildOptions);
  } else {
    run("npm", frontendBuild, frontendBuildOptions);
  }
  mkdirSync(join(resources, "adapters"), { recursive: true });
  for (const arch of arches) {
    const env = { ...environment, GOOS: target.goos, GOARCH: arch === "x64" ? "amd64" : arch, CGO_ENABLED: "0" };
    const outputs = {};
    for (const binary of ["suxuan-hub", "suxuan-mcp", "suxuan-studio"]) {
      const directory = join(resources, binary);
      rmSync(directory, { recursive: true, force: true });
      mkdirSync(directory, { recursive: true });
      const output = join(directory, `${binary}${target.extension}`);
      run(environment.GO?.trim() || "go", ["build", "-trimpath", "-ldflags=-s -w", "-o", output, `./src/backend/cmd/${binary}`], { env });
      if (!existsSync(output)) throw new Error(`Go build did not produce ${output}`);
      outputs[binary] = output;
    }
    packagePlugin({ platform, arch, outputDir: join(resources, "codex-plugin"), bridgePath: outputs["suxuan-mcp"] });
    const builder = join(desktopDir, "node_modules", ".bin", host === "win32" ? "electron-builder.cmd" : "electron-builder");
    run(builder, [target.builderFlag, format, `--${arch}`], { cwd: desktopDir });
  }
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  if (process.argv.includes("--help")) console.log("Usage: npm run package -- --platform mac|windows --arch arm64,x64 [--format dmg|nsis|portable|dir]");
  else packageDesktop();
}
