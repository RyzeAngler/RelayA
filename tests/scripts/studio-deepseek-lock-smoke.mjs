#!/usr/bin/env node
// Explicit native SDK lifecycle smoke; never run automatically or install a CLI.
// Usage: node studio-deepseek-lock-smoke.mjs /absolute/path/to/dsh /evidence/dir
import assert from "node:assert/strict";
import { spawn, execFile } from "node:child_process";
import { randomUUID } from "node:crypto";
import { mkdir, readFile, readdir, stat, writeFile } from "node:fs/promises";
import { homedir } from "node:os";
import path from "node:path";
import { promisify } from "node:util";
import * as zlib from "node:zlib";

const [cliArgument, evidenceArgument] = process.argv.slice(2);
assert(cliArgument && evidenceArgument, "supply an existing dsh CLI and evidence directory");
const cli = path.resolve(cliArgument);
const evidenceDirectory = path.resolve(evidenceArgument);
const evidencePath = path.join(evidenceDirectory, "deepseek-native-lock.json");
const workingDirectory = process.cwd();
const nativeEnvironment = Object.fromEntries(Object.entries(process.env).filter(([key]) => !["SUXUAN_API_TOKEN", "SUXUAN_STUDIO_API_TOKEN", "SUXUAN_DEV_API_TOKEN", "VITE_SUXUAN_API_TOKEN", "VITE_SUXUAN_STUDIO_API_TOKEN"].includes(key.toUpperCase())));
// Preserve the full launch environment. Never read credential values or override
// DSH_HOME/HOME, and never delete any native session artifact, including its lock.
const nativeHome = process.env.DSH_HOME?.trim()
  ? path.resolve(expandHome(process.env.DSH_HOME))
  : path.join(homedir(), ".dsh");
const sessionId = randomUUID();
const owned = new Set();
const evidence = {
  agent: "deepseek-harness",
  scope: "real SDK lifecycle and cross-process native session lock only; no model inference or graphical UI verification",
  started_at: new Date().toISOString(),
  native_home_inherited: true,
  dsh_home_override_present: Boolean(process.env.DSH_HOME?.trim()),
  native_home: nativeHome,
  session_id: sessionId,
  model_prompt_sent: false,
  rounds: [],
  passed: false,
};

for (const signal of ["SIGINT", "SIGTERM"]) {
  process.once(signal, () => {
    for (const peer of owned) peer.kill();
    process.exit(signal === "SIGINT" ? 130 : 143);
  });
}

class SDKPeer {
  constructor() {
    this.pending = new Map();
    this.nextId = 0;
    this.buffer = "";
    this.diagnostics = "";
    this.methods = [];
    this.notifications = 0;
    this.child = spawn(cli, ["--profile", "sdk"], {
      cwd: workingDirectory,
      env: nativeEnvironment,
      detached: process.platform !== "win32",
      stdio: ["pipe", "pipe", "pipe"],
      windowsHide: true,
    });
    owned.add(this);
    this.closed = new Promise((resolve) => {
      this.child.once("close", (code, signal) => {
        this.exit = { code, signal };
        owned.delete(this);
        this.fail(new Error(`SDK exited before pending response: ${code ?? signal}; ${this.diagnostics}`));
        resolve(this.exit);
      });
    });
    this.child.once("error", (error) => this.fail(error));
    this.child.stdin.on("error", (error) => this.fail(error));
    this.child.stderr.setEncoding("utf8");
    this.child.stderr.on("data", (chunk) => { this.diagnostics = (this.diagnostics + chunk).slice(-3000); });
    this.child.stdout.setEncoding("utf8");
    this.child.stdout.on("data", (chunk) => this.receive(chunk));
  }

  receive(chunk) {
    this.buffer += chunk;
    if (this.buffer.length > 16 * 1024 * 1024) {
      this.fail(new Error("SDK response exceeded bounded buffer"));
      this.kill();
      return;
    }
    while (this.buffer.includes("\n")) {
      const boundary = this.buffer.indexOf("\n");
      const line = this.buffer.slice(0, boundary).trim();
      this.buffer = this.buffer.slice(boundary + 1);
      if (!line) continue;
      try {
        const frame = JSON.parse(line);
        assert.equal(frame.jsonrpc, "2.0", "SDK stdout must contain JSON-RPC 2.0");
        if (frame.method) {
          assert.equal(frame.id, undefined, "lifecycle smoke must not request interactive approval");
          this.notifications++;
          continue;
        }
        const pending = this.pending.get(frame.id);
        assert(pending, `unexpected SDK response ID: ${frame.id}`);
        this.pending.delete(frame.id);
        clearTimeout(pending.timer);
        if (frame.error) pending.reject(new Error(`${pending.method}: ${JSON.stringify(frame.error)}`));
        else pending.resolve(frame.result);
      } catch (error) {
        this.fail(error);
      }
    }
  }

  fail(error) {
    for (const request of this.pending.values()) {
      clearTimeout(request.timer);
      request.reject(error);
    }
    this.pending.clear();
  }

  call(method, params) {
    assert(!this.exit, "cannot call an exited SDK process");
    const id = ++this.nextId;
    this.methods.push(method);
    return new Promise((resolve, reject) => {
      const timer = setTimeout(() => {
        this.pending.delete(id);
        reject(new Error(`SDK ${method} timed out; ${this.diagnostics}`));
      }, 30_000);
      this.pending.set(id, { method, resolve, reject, timer });
      this.child.stdin.write(JSON.stringify({ jsonrpc: "2.0", id, method, ...(params === undefined ? {} : { params }) }) + "\n");
    });
  }

  async initialize() {
    const result = await this.call("initialize", {
      cwd: workingDirectory,
      provider: nativeEnvironment.SUXUAN_STUDIO_DEEPSEEK_PROVIDER || nativeEnvironment.DSH_PROVIDER || "deepseek-official",
      model: nativeEnvironment.DSH_MODEL || "deepseek-flash",
    });
    assert.equal(result.serverInfo.name, "deepseek-harness-sdk-runtime");
    return result;
  }

  async shutdown() {
    await this.call("shutdown");
    this.child.stdin.end();
    const exit = await withTimeout(this.closed, 10_000, "SDK shutdown did not exit");
    assert.equal(exit.code, 0, `SDK shutdown failed: ${JSON.stringify(exit)}`);
    return exit;
  }

  kill() {
    if (this.exit || !this.child.pid) return;
    if (process.platform === "win32") {
      spawn("taskkill", ["/PID", String(this.child.pid), "/T", "/F"], { stdio: "ignore", windowsHide: true });
    } else {
      try { process.kill(-this.child.pid, "SIGKILL"); }
      catch (error) { if (error.code !== "ESRCH") throw error; }
    }
  }

  async cleanup() {
    if (!this.exit) {
      this.kill();
      await withTimeout(this.closed, 5000, "owned SDK process did not exit after cleanup");
    }
  }
}

function expandHome(value) {
  if (value === "~") return homedir();
  return /^~[/\\]/.test(value) ? path.join(homedir(), value.slice(2)) : value;
}

function projectKey(cwd) {
  let readable = "";
  let separatorRun = false;
  for (let i = 0; i < cwd.length; i++) {
    const character = cwd[i];
    if ("/\\:".includes(character)) {
      if (!separatorRun) readable += "-";
      separatorRun = true;
    } else {
      readable += /[A-Za-z0-9._-]/.test(character)
        ? character
        : "~" + cwd.charCodeAt(i).toString(16).toUpperCase().padStart(4, "0");
      separatorRun = false;
    }
  }
  return `--${(readable.replace(/^-+/, "") || "root").slice(0, 251)}--`;
}

async function withTimeout(promise, milliseconds, message) {
  let timer;
  try {
    return await Promise.race([
      promise,
      new Promise((_, reject) => { timer = setTimeout(() => reject(new Error(message)), milliseconds); }),
    ]);
  } finally { clearTimeout(timer); }
}

async function readOwnSession() {
  const directory = path.join(nativeHome, "sessions", projectKey(workingDirectory), sessionId);
  const files = await readdir(directory);
  const filename = files.filter((name) => /^session(?:\.v\d+)?\.jsonl(?:\.zstd)?$/.test(name)).sort().at(-1);
  assert(filename, "SDK did not persist a native session generation");
  const raw = await readFile(path.join(directory, filename));
  const text = filename.endsWith(".zstd") ? zlib.zstdDecompressSync(raw).toString("utf8") : raw.toString("utf8");
  const rows = text.trim().split("\n").map((line) => JSON.parse(line));
  assert.equal(rows[0].type, "session");
  assert.equal(rows[0].id, sessionId);
  assert.equal(rows[0].cwd, workingDirectory);
  const lock = await stat(path.join(directory, "session.lock"));
  assert(lock.isFile(), "POSIX native session.lock must remain in place");
  return {
    directory,
    generation: filename,
    header_session_id: rows[0].id,
    header_cwd_matches: true,
    records: rows.length,
    lock_file_preserved: true,
    read_scope: "only this smoke-created session directory; no other native session read",
  };
}

try {
  const { stdout } = await promisify(execFile)(cli, ["--version"], { timeout: 15_000, maxBuffer: 64 * 1024, env: nativeEnvironment });
  evidence.cli_version = stdout.trim();
  for (let index = 0; index < 3; index++) {
    const peer = new SDKPeer();
    try {
      const initialized = await peer.initialize();
      if (index > 0) await peer.call("session/resume", { sessionId });
      const directory = await peer.call("session/working-directory/get", { sessionId });
      assert.equal(directory.cwd, workingDirectory);
      const exit = await peer.shutdown();
      evidence.rounds.push({
        round: index + 1,
        session_id: sessionId,
        operation: index === 0 ? "create_without_model" : "resume_after_previous_process_exit",
        server: initialized.serverInfo,
        process_exit: exit,
        requests: peer.methods,
        notifications: peer.notifications,
        native_session: await readOwnSession(),
      });
    } finally { await peer.cleanup(); }
  }
  // Independent final reader also reacquires the last round's native write
  // lease via the official resume operation. It then releases it by shutdown.
  const verifier = new SDKPeer();
  try {
    await verifier.initialize();
    await verifier.call("session/resume", { sessionId });
    const exit = await verifier.shutdown();
    evidence.final_resume_probe = { session_id: sessionId, process_exit: exit, requests: verifier.methods, passed: true };
  } finally { await verifier.cleanup(); }
  assert(evidence.rounds.every((round) => round.requests.every((method) => !["session/prompt", "session/query"].includes(method))));
  evidence.passed = true;
} catch (error) {
  evidence.error = error instanceof Error ? error.message : String(error);
  process.exitCode = 1;
} finally {
  const cleanup = await Promise.allSettled([...owned].map((peer) => peer.cleanup()));
  const failures = cleanup.filter((result) => result.status === "rejected");
  if (failures.length) {
    evidence.passed = false;
    evidence.cleanup_errors = failures.map((result) => String(result.reason));
    process.exitCode = 1;
  }
  evidence.finished_at = new Date().toISOString();
  await mkdir(evidenceDirectory, { recursive: true });
  await writeFile(evidencePath, JSON.stringify(evidence, null, 2) + "\n");
  console.log(JSON.stringify({ passed: evidence.passed, session_id: sessionId, rounds: evidence.rounds.length, model_prompt_sent: false, evidence: evidencePath, ...(evidence.error ? { error: evidence.error } : {}) }));
}
