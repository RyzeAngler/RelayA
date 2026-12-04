import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { mkdtempSync, writeFileSync, rmSync, readFileSync, readdirSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import test from "node:test";
import { commandInvocation, packageDesktop, packageOptions } from "../../scripts/package-desktop.mjs";

test("desktop package rejects empty missing and partially empty architectures before any build", () => {
  for (const argv of [["--arch"], ["--arch="], ["--arch=  "], ["--arch", ""], ["--arch", "  "], ["--arch", "--format", "dir"], ["--arch", ","], ["--arch", "arm64,,x64"]]) {
    assert.throws(() => packageOptions(argv), /requires|Unsupported/);
  }
  assert.deepEqual(packageOptions(["--platform", "mac", "--arch", "arm64,x64", "--format", "dir"]).arches, ["arm64", "x64"]);
  assert.throws(() => execFileSync(process.execPath, [resolve("scripts/package-desktop.mjs"), "--arch", ""], { stdio: "pipe" }), /requires a non-empty value/);
});

test("Windows cmd invocation quotes the script and each spaced argument without shell expansion", () => {
  const result = commandInvocation("C:\\Suxuan Tools\\npm.cmd", ["--prefix", "C:\\Work & QA\\Suxuan", "run", "build"], "win32", { ComSpec: "C:\\Windows\\System32\\cmd.exe" });
  assert.equal(result.command, "C:\\Windows\\System32\\cmd.exe");
  assert.deepEqual(result.args, ["/d", "/s", "/v:off", "/c", '""C:\\Suxuan Tools\\npm.cmd" "--prefix" "C:\\Work & QA\\Suxuan" "run" "build""']);
  assert.deepEqual(result.options, { shell: false, windowsVerbatimArguments: true });
  for (const value of ["%PATH%", 'bad"arg', "line\nbreak"]) assert.throws(() => commandInvocation("npm.cmd", [value], "win32"), /Unsupported character/);
  assert.deepEqual(commandInvocation("/go tools/go", ["build", "-ldflags=-s -w"], "darwin"), {
    command: "/go tools/go", args: ["build", "-ldflags=-s -w"], options: { shell: false },
  });
});

test("desktop packaging honors GO and builds all three binaries for each architecture", (t) => {
  const root = mkdtempSync(join(tmpdir(), "Suxuan desktop package "));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const calls = [], plugins = [];
  packageDesktop({ argv: ["--platform", "windows", "--arch", "arm64,x64", "--format", "dir"], rootDirectory: root, host: "win32",
    environment: { GO: "C:\\Go Tools\\go.exe", ComSpec: "C:\\Windows\\System32\\cmd.exe", npm_execpath: "C:\\Node & npm\\node_modules\\npm\\bin\\npm-cli.js" },
    execute(command, args, options) {
      calls.push({ command, args, options });
      if (command === "C:\\Go Tools\\go.exe") writeFileSync(args[args.indexOf("-o") + 1], "native fixture");
    }, packagePlugin(options) { plugins.push(options); },
  });
  const builds = calls.filter((call) => call.command === "C:\\Go Tools\\go.exe");
  assert.equal(calls[0].options.env.SUXUAN_DESKTOP_BUILD, "1");
  assert.equal(calls[0].command, process.execPath);
  assert.deepEqual(calls[0].args, ["C:\\Node & npm\\node_modules\\npm\\bin\\npm-cli.js", "--prefix", join(root, "src", "frontend"), "run", "build"]);
  assert.equal(calls[0].options.shell, false);
  assert.deepEqual(readdirSync(join(root, "desktop/resources/adapters")), []);
  const desktop = JSON.parse(readFileSync(new URL("../../desktop/package.json", import.meta.url), "utf8"));
  assert.ok(desktop.build.extraResources.some(({ from, to }) => from === "resources/adapters" && to === "adapters"));
  assert.equal(builds.length, 6);
  assert.deepEqual(builds.map((call) => call.options.env.GOARCH), ["arm64", "arm64", "arm64", "amd64", "amd64", "amd64"]);
  for (const call of builds) {
    assert.equal(call.options.env.GOOS, "windows");
    assert.equal(call.options.shell, false);
    assert.ok(call.args.includes("-ldflags=-s -w"));
  }
  assert.deepEqual(builds.slice(0, 3).map((call) => call.args.at(-1)), ["suxuan-hub", "suxuan-mcp", "suxuan-studio"].map((name) => `./src/backend/cmd/${name}`));
  assert.equal(plugins.length, 2);
  assert.ok(calls.filter((call) => call.command.endsWith("cmd.exe")).every((call) => call.args.includes("/v:off") && call.options.windowsVerbatimArguments));
  assert.equal(readFileSync(join(root, "desktop/resources/suxuan-studio/suxuan-studio.exe"), "utf8"), "native fixture");
});

test("Makefile Studio uses its dedicated development token without token argv", () => {
  const output = execFileSync("make", ["-n", "studio", "SUXUAN_API_TOKEN=hub-only-marker", "SUXUAN_STUDIO_API_TOKEN=studio-only-marker"], { cwd: resolve(import.meta.dirname, "../.."), encoding: "utf8" });
  assert.match(output, /SUXUAN_STUDIO_API_TOKEN="studio-only-marker"/);
  assert.equal(output.includes("hub-only-marker"), false);
  assert.equal(output.includes("-api-token "), false);
});
