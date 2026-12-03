// Manual integration: node tests/scripts/studio-daemon-smoke.mjs <suxuan-studio> <evidence directory>
import assert from "node:assert/strict";
import { spawn, execFile } from "node:child_process";
import { promisify } from "node:util";
import { randomBytes } from "node:crypto";
import fs from "node:fs/promises";
import net from "node:net";
import os from "node:os";
import path from "node:path";
import { setTimeout as delay } from "node:timers/promises";

const executable = path.resolve(process.argv[2]);
const output = path.resolve(process.argv[3]);
const directory = await fs.mkdtemp(path.join(os.tmpdir(), "suxuan-daemon-smoke-"));
const token = randomBytes(32).toString("hex");
const nativeEnvironment = Object.fromEntries(Object.entries(process.env).filter(([key]) => !["SUXUAN_API_TOKEN", "SUXUAN_STUDIO_API_TOKEN", "SUXUAN_DEV_API_TOKEN", "VITE_SUXUAN_API_TOKEN", "VITE_SUXUAN_STUDIO_API_TOKEN"].includes(key.toUpperCase())));
const runFile = promisify(execFile);
const report = { passed: false, serviceStates: [], eventStates: [] };
const observedPIDs = new Set();
let child;
let stream;
let readEvents;
let failure;
const controller = new AbortController();
const ipc = process.platform === "win32" ? `\\\\.\\pipe\\suxuan-smoke-${randomBytes(6).toString("hex")}` : path.join(directory, "studio.sock");
async function until(operation, predicate, name, timeout = 15000) {
  const end = Date.now() + timeout;
  let last;
  while (Date.now() < end) {
    try { const value = await operation(); if (predicate(value)) return value; } catch (error) { last = error; }
    await delay(50);
  }
  throw new Error(`Timed out: ${name}${last ? ` (${last.message})` : ""}`);
}
async function port() {
  const server = net.createServer();
  await new Promise((resolve, reject) => { server.once("error", reject); server.listen(0, "127.0.0.1", resolve); });
  const result = server.address().port;
  await new Promise((resolve) => server.close(resolve));
  return result;
}
const address = `http://127.0.0.1:${await port()}`;
const origin = "http://127.0.0.1:18199";
async function api(route, method = "GET", body) {
  const response = await fetch(`${address}/api/studio/v1${route}`, {
    method, headers: { Origin: origin, Authorization: `Bearer ${token}`, "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body), signal: AbortSignal.timeout(15000),
  });
  const envelope = await response.json();
  assert.equal(response.headers.get("access-control-allow-origin"), origin);
  assert.ok(response.ok && envelope.code === 0, `${method} ${route} HTTP ${response.status}: ${JSON.stringify(envelope)}`);
  return envelope.data;
}
function remember(service) {
  report.serviceStates.push({ status: service.status, pid: service.pid });
  if (service.pid) observedPIDs.add(service.pid);
  return service;
}
function gone(pid) {
  try { process.kill(pid, 0); return false; } catch (error) { if (error.code === "ESRCH") return true; throw error; }
}
async function shutdown() {
  await new Promise((resolve, reject) => {
    const socket = net.createConnection(ipc);
    socket.setTimeout(2000, () => { socket.destroy(); reject(new Error("IPC shutdown timeout")); });
    socket.once("error", reject);
    socket.once("connect", () => socket.write(JSON.stringify({ jsonrpc: "2.0", id: "smoke-shutdown", method: "system.shutdown" }) + "\n"));
    socket.once("data", (data) => {
      const message = JSON.parse(data.toString().split("\n")[0]);
      socket.destroy();
      if (message.error) reject(new Error(message.error.message)); else resolve();
    });
  });
}
try {
  child = spawn(executable, ["-db", path.join(directory, "studio.db"), "-ipc", ipc, "-http", new URL(address).host, "-api-token-stdin", "-allowed-origin", origin], { stdio: ["pipe", "pipe", "pipe"], env: nativeEnvironment });
  child.stdin.end(token + "\n");
  let logs = "";
  child.stdout.on("data", (data) => { logs = (logs + data).slice(-8000); });
  child.stderr.on("data", (data) => { logs = (logs + data).slice(-8000); });
  await until(() => api("/health"), (value) => value.status === "ok", "Studio health");
  report.catalog = (await api("/agents/catalog")).agents.map(({ agent_type, available, version }) => ({ agent_type, available, version }));
  const pi = await runFile("which", ["pi"]).then(({ stdout }) => stdout.trim()).catch(() => "");
  report.piDetected = Boolean(pi && (await fs.stat(pi)).isFile());
  stream = await fetch(`${address}/api/studio/v1/events`, { headers: { Origin: origin, Authorization: `Bearer ${token}` }, signal: controller.signal });
  assert.equal(stream.status, 200);
  assert.equal(stream.headers.get("access-control-allow-origin"), origin);
  const reader = stream.body.getReader();
  readEvents = (async () => {
    const decoder = new TextDecoder(); let buffer = "";
    try {
      while (true) {
        const { value, done } = await reader.read(); if (done) return;
        buffer += decoder.decode(value, { stream: true });
        let boundary;
        while ((boundary = buffer.indexOf("\n\n")) >= 0) {
          const block = buffer.slice(0, boundary); buffer = buffer.slice(boundary + 2);
          const data = block.split("\n").find((line) => line.startsWith("data: "));
          if (data) { const event = JSON.parse(data.slice(6)); report.eventStates.push(event.service.status); }
        }
      }
    } catch (error) { if (error.name !== "AbortError") throw error; }
    finally { reader.releaseLock(); }
  })().catch((error) => { failure ||= error; });
  const daemonPort = await port();
  const marker = path.join(directory, "daemon-pids.json");
  const script = `const fs=require("node:fs"),http=require("node:http"),{spawn}=require("node:child_process");const child=spawn(process.execPath,["-e","setInterval(()=>{},1000)"],{stdio:"ignore"});const server=http.createServer((q,s)=>s.end("ok"));server.listen(${daemonPort},"127.0.0.1",()=>fs.writeFileSync(${JSON.stringify(marker)},JSON.stringify({parent:process.pid,child:child.pid})));process.on("SIGTERM",()=>{server.close();child.once("exit",()=>process.exit(0));child.kill("SIGTERM");});`;
  const registered = remember(await api("/background-services", "POST", { name: "真实后台验收", command: process.execPath, args: ["-e", script], working_dir: directory, port_hint: daemonPort }));
  const route = `/background-services/${registered.id}`;
  const first = remember(await api(`${route}/start`, "POST"));
  assert.equal(first.status, "running");
  const firstTree = await until(async () => JSON.parse(await fs.readFile(marker, "utf8")), (value) => value.parent === first.pid, "daemon process tree");
  observedPIDs.add(firstTree.child);
  assert.equal((await api(route)).pid, first.pid);
  const second = remember(await api(`${route}/restart`, "POST"));
  assert.notEqual(second.pid, first.pid);
  await until(async () => [firstTree.parent, firstTree.child].every(gone), Boolean, "first process tree exit");
  const secondTree = await until(async () => JSON.parse(await fs.readFile(marker, "utf8")), (value) => value.parent === second.pid, "restarted process tree");
  observedPIDs.add(secondTree.child);
  remember(await api(`${route}/stop`, "POST"));
  await until(async () => [secondTree.parent, secondTree.child].every(gone), Boolean, "second process tree exit");
  await api(route, "DELETE");
  await until(async () => report.eventStates, (states) => states.includes("running") && states.includes("stopped") && states.includes("starting"), "real service state events");
  report.processTrees = [firstTree, secondTree];
  report.passed = true;
} catch (error) {
  failure = error;
  report.error = error.message;
} finally {
  controller.abort();
  const errors = [];
  if (readEvents) { try { await readEvents; } catch (error) { errors.push(error.message); } }
  if (child && child.exitCode === null && child.signalCode === null) {
    try { await shutdown(); } catch (error) { errors.push(error.message); child.kill("SIGTERM"); }
    try { await until(async () => child.exitCode !== null || child.signalCode !== null, Boolean, "Studio exit"); }
    catch (error) {
      errors.push(error.message); child.kill("SIGKILL");
      await until(async () => child.exitCode !== null || child.signalCode !== null, Boolean, "forced Studio exit", 3000).catch((error) => errors.push(error.message));
    }
  }
  for (const pid of observedPIDs) {
    if (!gone(pid)) {
      errors.push(`owned daemon PID ${pid} survived shutdown`); process.kill(pid, "SIGTERM");
      const stopped=await until(async () => gone(pid), Boolean, "owned daemon exit", 2000).catch(()=>false);
      if (!stopped) { process.kill(pid,"SIGKILL");await until(async()=>gone(pid),Boolean,"forced owned daemon exit",3000).catch(error=>errors.push(error.message)); }
    }
  }
  report.cleanExit = child?.exitCode === 0 && [...observedPIDs].every(gone);
  report.cleanupErrors = errors;
  report.passed &&= report.cleanExit && errors.length === 0 && !failure;
  await fs.mkdir(output, { recursive: true });
  await fs.writeFile(path.join(output, "daemon-native.json"), JSON.stringify(report, null, 2) + "\n");
  await fs.rm(directory, { recursive: true, force: true });
}
if (failure || !report.passed) throw failure || new Error("daemon smoke cleanup failed");
console.log(`PASS: real Studio REST/SSE, daemon start/restart/stop, both process trees reaped and clean shutdown; Pi ${report.piDetected ? "detected" : "not detected (not verified)"}`);
