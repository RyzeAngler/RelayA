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
  const home = fs.mkdtempSync(path.join(os.tmpdir(), "suxuan-provider-home-"));
  t.after(() => fs.rmSync(home, { recursive: true, force: true }));
  return home;
}

test("adds user-level macOS provider directories without replacing the inherited PATH", async (t) => {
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

test("uses the existing Windows Path key and adds the current user's npm bin", async (t) => {
  const home = temporaryHome(t);
  const npmBin = path.join(home, "AppData", "Roaming", "npm");
  fs.mkdirSync(npmBin, { recursive: true });

  const environment = await buildProviderEnvironment(
    { Path: "C:\\Windows\\System32", APPDATA: path.join(home, "AppData", "Roaming") },
    "win32",
    home,
    { resolveShellEnvironment: false },
  );

  assert.equal(environment.PATH, undefined);
  assert.ok(environment.Path.split(";").includes(npmBin));
  assert.equal(environment.Path.split(";")[0], "C:\\Windows\\System32");
});

test("uses the shell environment before adding provider directories", async (t) => {
  const home = temporaryHome(t);
  const shellBin = path.join(home, "shell-bin");
  fs.mkdirSync(shellBin, { recursive: true });

  const environment = await buildProviderEnvironment(
    { PATH: "/inherited", HOME: home },
    "darwin",
    home,
    { shellEnvironment: { PATH: shellBin, SUXUAN_SHELL_ENV: "loaded" } },
  );

  assert.equal(environment.PATH.split(":")[0], shellBin);
  assert.equal(environment.SUXUAN_SHELL_ENV, "loaded");
});

test("parses shell environment output without allowing profile noise to corrupt the first entry", () => {
  const output = "profile loaded\nPATH=/shell/bin\0HOME=/Users/test\0";
  assert.deepEqual(parseEnvironmentOutput(output, "darwin"), {
    PATH: "/shell/bin",
    HOME: "/Users/test",
  });
});

test("resolves the macOS shell as an interactive login shell", async () => {
  let invocation;
  const result = await resolveShellEnvironment(
    { SHELL: "/bin/zsh", PATH: "/inherited" },
    "darwin",
    {
      async execFile(command, args, options) {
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

test("uses the platform login shell when SHELL is not present", async () => {
  let invocation;
  const originalUserInfo = os.userInfo;
  os.userInfo = () => ({ shell: "/bin/fish" });
  try {
    await resolveShellEnvironment(
      { PATH: "/inherited" },
      "darwin",
      {
        async execFile(command, args) {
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

test("resolves the Windows shell environment with cmd without invoking a shell string", async () => {
  let invocation;
  const result = await resolveShellEnvironment(
    { ComSpec: "C:\\Windows\\System32\\cmd.exe", Path: "C:\\Windows\\System32" },
    "win32",
    {
      async execFile(command, args) {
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

test("provider environment resolution is asynchronous, shared and strips inherited and shell management tokens", async () => {
  const { createProviderEnvironmentResolver } = require("../../desktop/provider-environment.cjs");
  let release;
  const barrier = new Promise((resolve) => { release = resolve; });
  let invocations = 0;
  const resolve = createProviderEnvironmentResolver(() => buildProviderEnvironment(
    { PATH: "/bin", SHELL: "/bin/zsh", SUXUAN_API_TOKEN: "hub-secret", SUXUAN_STUDIO_API_TOKEN: "studio-secret", SUXUAN_DEV_API_TOKEN: "dev-secret", VITE_SUXUAN_API_TOKEN: "vite-hub", VITE_SUXUAN_STUDIO_API_TOKEN: "vite-studio" },
    "darwin", "/nonexistent", {
      async execFile(_command, _args, options) {
        invocations++;
        assert.equal(options.env.SUXUAN_API_TOKEN, undefined);
        assert.equal(options.env.SUXUAN_STUDIO_API_TOKEN, undefined);
        assert.equal(options.env.SUXUAN_DEV_API_TOKEN, undefined);
        assert.equal(options.env.VITE_SUXUAN_API_TOKEN, undefined);
        assert.equal(options.env.VITE_SUXUAN_STUDIO_API_TOKEN, undefined);
        await barrier;
        return { stdout: "PATH=/shell/bin\0SUXUAN_API_TOKEN=shell-secret\0SUXUAN_STUDIO_API_TOKEN=shell-studio\0VITE_SUXUAN_API_TOKEN=shell-vite\0VITE_SUXUAN_STUDIO_API_TOKEN=shell-vite-studio\0CODEX_HOME=/codex\0" };
      },
    },
  ));
  const first = resolve();
  const second = resolve();
  await new Promise((done) => setImmediate(done));
  assert.equal(invocations, 1);
  release();
  const [left, right] = await Promise.all([first, second]);
  assert.equal(left.PATH.split(":")[0], "/shell/bin");
  assert.equal(left.CODEX_HOME, "/codex");
  for (const key of ["SUXUAN_API_TOKEN", "SUXUAN_STUDIO_API_TOKEN", "SUXUAN_DEV_API_TOKEN", "VITE_SUXUAN_API_TOKEN", "VITE_SUXUAN_STUDIO_API_TOKEN"]) assert.equal(left[key], undefined);
  left.CODEX_HOME = "mutated";
  assert.equal(right.CODEX_HOME, "/codex");
  assert.equal((await resolve()).CODEX_HOME, "/codex");
});
