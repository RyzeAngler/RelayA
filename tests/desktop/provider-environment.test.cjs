const assert = require("node:assert/strict");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const test = require("node:test");

const {
  buildProviderEnvironment,
  buildProviderPath,
  parseEnvironmentOutput,
  resolveShellEnvironment,
} = require("../../desktop/provider-environment.cjs");

function temporaryHome(t) {
  const home = fs.mkdtempSync(path.join(os.tmpdir(), "relaya-provider-home-"));
  t.after(() => fs.rmSync(home, { recursive: true, force: true }));
  return home;
}

test("adds user-level macOS provider directories without replacing the inherited PATH", (t) => {
  const home = temporaryHome(t);
  const localBin = path.join(home, ".local", "bin");
  const nvmBin = path.join(home, ".nvm", "versions", "node", "v22.0.0", "bin");
  fs.mkdirSync(localBin, { recursive: true });
  fs.mkdirSync(nvmBin, { recursive: true });

  const result = buildProviderPath({
    currentPath: "/usr/bin",
    environment: {},
    homeDirectory: home,
    platform: "darwin",
  }).split(":");

  assert.equal(result[0], "/usr/bin");
  assert.ok(result.includes(localBin));
  assert.ok(result.includes(nvmBin));
});

test("uses the existing Windows Path key and adds the current user's npm bin", (t) => {
  const home = temporaryHome(t);
  const npmBin = path.join(home, "AppData", "Roaming", "npm");
  fs.mkdirSync(npmBin, { recursive: true });

  const environment = buildProviderEnvironment(
    { Path: "C:\\Windows\\System32", APPDATA: path.join(home, "AppData", "Roaming") },
    "win32",
    home,
    { resolveShellEnvironment: false },
  );

  assert.equal(environment.PATH, undefined);
  assert.ok(environment.Path.split(";").includes(npmBin));
  assert.equal(environment.Path.split(";")[0], "C:\\Windows\\System32");
});

test("uses the shell environment before adding provider directories", (t) => {
  const home = temporaryHome(t);
  const shellBin = path.join(home, "shell-bin");
  fs.mkdirSync(shellBin, { recursive: true });

  const environment = buildProviderEnvironment(
    { PATH: "/inherited", HOME: home },
    "darwin",
    home,
    { shellEnvironment: { PATH: shellBin, RELAYA_SHELL_ENV: "loaded" } },
  );

  assert.equal(environment.PATH.split(":")[0], shellBin);
  assert.equal(environment.RELAYA_SHELL_ENV, "loaded");
});

test("parses shell environment output without allowing profile noise to corrupt the first entry", () => {
  const output = "profile loaded\nPATH=/shell/bin\0HOME=/Users/test\0";
  assert.deepEqual(parseEnvironmentOutput(output, "darwin"), {
    PATH: "/shell/bin",
    HOME: "/Users/test",
  });
});

test("resolves the macOS shell as an interactive login shell", () => {
  let invocation;
  const result = resolveShellEnvironment(
    { SHELL: "/bin/zsh", PATH: "/inherited" },
    "darwin",
    {
      spawnSync(command, args, options) {
        invocation = { command, args, options };
        return { status: 0, stdout: "PATH=/shell/bin\0" };
      },
    },
  );

  assert.deepEqual(result, { PATH: "/shell/bin" });
  assert.deepEqual(invocation, {
    command: "/bin/zsh",
    args: ["-ilc", "env -0"],
    options: {
      env: { SHELL: "/bin/zsh", PATH: "/inherited" },
      encoding: "utf8",
      timeout: 5000,
      maxBuffer: 1024 * 1024,
      windowsHide: true,
    },
  });
});

test("uses the platform login shell when SHELL is not present", () => {
  let invocation;
  const originalUserInfo = os.userInfo;
  os.userInfo = () => ({ shell: "/bin/fish" });
  try {
    resolveShellEnvironment(
      { PATH: "/inherited" },
      "darwin",
      {
        spawnSync(command, args) {
          invocation = { command, args };
          return { status: 0, stdout: "PATH=/shell/bin\0" };
        },
      },
    );
  } finally {
    os.userInfo = originalUserInfo;
  }

  assert.deepEqual(invocation, { command: "/bin/fish", args: ["-ilc", "env -0"] });
});

test("resolves the Windows shell environment with cmd without invoking a shell string", () => {
  let invocation;
  const result = resolveShellEnvironment(
    { ComSpec: "C:\\Windows\\System32\\cmd.exe", Path: "C:\\Windows\\System32" },
    "win32",
    {
      spawnSync(command, args) {
        invocation = { command, args };
        return { status: 0, stdout: "Path=C:\\Tools\\bin\r\n" };
      },
    },
  );

  assert.deepEqual(result, { Path: "C:\\Tools\\bin" });
  assert.deepEqual(invocation, {
    command: "C:\\Windows\\System32\\cmd.exe",
    args: ["/d", "/s", "/c", "set"],
  });
});
