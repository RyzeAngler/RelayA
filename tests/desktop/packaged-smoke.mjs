// Run after packaging: node tests/desktop/packaged-smoke.mjs <app executable> <evidence directory>
// Uses Electron's main-process inspector; no application test hooks or fake services.
import assert from "node:assert/strict";
import { spawn, execFile } from "node:child_process";
import { promisify } from "node:util";
import dgram from "node:dgram";
import fs from "node:fs/promises";
import net from "node:net";
import os from "node:os";
import path from "node:path";
import { setTimeout as delay } from "node:timers/promises";

const binary = path.resolve(process.argv[2]);
const output = path.resolve(process.argv[3]);
await fs.mkdir(output, { recursive: true });
const data = await fs.mkdtemp(path.join(os.tmpdir(), "suxuan-packaged-"));
const tcp = net.createServer();
const udp = dgram.createSocket("udp4");
let child;
let debuggerSocket;
let released = false;
let evaluate;
let lastSnapshot;
let failure;
const runFile = promisify(execFile);
let projectDirectory = path.join(data, "smoke-project");
const daemonTag = `suxuan-packaged-daemon-${path.basename(data)}`;
const report = {
  platform: process.platform,
  architecture: process.arch,
  packaged: true,
  checks: [],
  viewportMode: "CDP device metrics in the real packaged renderer",
  screenshots: [],
};
async function until(operation, predicate, label, timeout = 30000) {
  const deadline = Date.now() + timeout;
  let lastError;
  while (Date.now() < deadline) {
    try {
      const value = await operation();
      if (predicate(value)) return value;
    } catch (error) {
      lastError = error;
    }
    await delay(100);
  }
  throw new Error(
    `Timed out: ${label}${lastError ? `: ${lastError.message}` : ""}`,
  );
}
async function releasePorts() {
  if (released) return;
  released = true;
  await Promise.all([
    new Promise((resolve, reject) =>
      tcp.close((error) => (error ? reject(error) : resolve())),
    ),
    new Promise((resolve) => udp.close(resolve)),
  ]);
}
function connectInspector(url) {
  return new Promise((resolve, reject) => {
    const socket = new WebSocket(url);
    const pending = new Map();
    let sequence = 0;
    socket.addEventListener("error", reject, { once: true });
    socket.addEventListener("message", ({ data }) => {
      const message = JSON.parse(data);
      const entry = pending.get(message.id);
      if (!entry) return;
      pending.delete(message.id);
      clearTimeout(entry.timer);
      if (message.error) entry.reject(new Error(message.error.message));
      else entry.resolve(message.result);
    });
    socket.addEventListener(
      "open",
      () =>
        resolve({
          socket,
          async evaluate(expression) {
            const response = await new Promise((resolve, reject) => {
              const id = ++sequence;
              const timer = setTimeout(() => {
                pending.delete(id);
                reject(new Error("Inspector call timed out"));
              }, 20000);
              pending.set(id, { resolve, reject, timer });
              socket.send(
                JSON.stringify({
                  id,
                  method: "Runtime.evaluate",
                  params: {
                    expression,
                    awaitPromise: true,
                    returnByValue: true,
                  },
                }),
              );
            });
            if (response.exceptionDetails)
              throw new Error(
                response.exceptionDetails.text +
                  ": " +
                  response.exceptionDetails.exception?.description,
              );
            return response.result.value;
          },
        }),
      { once: true },
    );
  });
}
const electron = 'process.mainModule.require("electron")';
const windowExpression = `${electron}.BrowserWindow.getAllWindows()[0]`;
function inRenderer(source) {
  return evaluate(
    `${windowExpression}.webContents.executeJavaScript(${JSON.stringify(source)})`,
  );
}
async function snapshot() {
  lastSnapshot = await inRenderer("window.suxuanDesktop.services.getState()");
  return lastSnapshot;
}
async function capture(name) {
  const target = path.join(output, name);
  const viewport = await inRenderer(
    "({width:innerWidth,height:innerHeight,deviceScaleFactor:devicePixelRatio})",
  );
  assert.equal(
    viewport.deviceScaleFactor,
    1,
    "device metrics must fix screenshot pixels to CSS pixels",
  );
  await ensureRendererDebugger();
  await evaluate(
    `${windowExpression}.webContents.debugger.sendCommand("Page.captureScreenshot",{format:"png",fromSurface:true,captureBeyondViewport:true,clip:{x:0,y:0,width:${viewport.width},height:${viewport.height},scale:1}}).then(({data})=>process.mainModule.require("node:fs").writeFileSync(${JSON.stringify(target)},Buffer.from(data,"base64"))).then(()=>true)`,
  );
  const png = await fs.readFile(target);
  const pixels = { width: png.readUInt32BE(16), height: png.readUInt32BE(20) };
  assert.deepEqual(
    pixels,
    { width: viewport.width, height: viewport.height },
    `${name} must capture the complete requested CSS viewport`,
  );
  report.screenshots.push({ name, cssViewport: viewport, png: pixels });
}
async function ensureRendererDebugger() {
  await evaluate(
    `(()=>{const debug=${windowExpression}.webContents.debugger;if(!debug.isAttached())debug.attach("1.3");return true;})()`,
  );
}
async function setViewport(width, height) {
  await ensureRendererDebugger();
  await evaluate(
    `${windowExpression}.webContents.debugger.sendCommand("Emulation.setDeviceMetricsOverride",{width:${width},height:${height},deviceScaleFactor:1,mobile:false}).then(()=>true)`,
  );
  const actual = await until(
    () => inRenderer("({width:innerWidth,height:innerHeight})"),
    (size) => size.width === width && size.height === height,
    "requested CSS viewport dimensions",
  );
  assert.deepEqual(
    actual,
    { width, height },
    "native OS window constraints must not silently alter the tested CSS viewport",
  );
  await inRenderer(
    "new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(()=>resolve(true))))",
  );
  return actual;
}
function sanitized(state) {
  return Object.fromEntries(
    Object.entries(state).map(([name, value]) => [
      name,
      { ...value, apiToken: value.apiToken ? "[redacted]" : "" },
    ]),
  );
}
async function clickButton(label, scope = "document") {
  return inRenderer(
    `(()=>{const root=${scope};const button=[...root.querySelectorAll("button")].find(button=>button.textContent.trim()===${JSON.stringify(label)});if(!button)throw new Error("button missing: "+${JSON.stringify(label)});button.click();return true;})()`,
  );
}
async function studioRequest(route, method = "GET", body) {
  const response = await inRenderer(
    `(async()=>{const {studio}=await window.suxuanDesktop.services.getState();const response=await fetch(studio.baseUrl+"/api/studio/v1"+${JSON.stringify(route)},{method:${JSON.stringify(method)},headers:{Authorization:"Bearer "+studio.apiToken,"Content-Type":"application/json"},body:${body === undefined ? "undefined" : JSON.stringify(JSON.stringify(body))},signal:AbortSignal.timeout(15000)});return {status:response.status,envelope:await response.json()};})()`,
  );
  assert.ok(
    response.status >= 200 && response.status < 300,
    `${method} ${route}: HTTP ${response.status} ${response.envelope.message}`,
  );
  assert.equal(
    response.envelope.code,
    0,
    `${method} ${route}: ${response.envelope.message}`,
  );
  return response.envelope.data;
}
function processGone(pid) {
  try {
    process.kill(pid, 0);
    return false;
  } catch (error) {
    if (error.code === "ESRCH") return true;
    throw error;
  }
}
async function inspectStudioPages() {
  await fs.mkdir(projectDirectory, { recursive: true });
  // macOS exposes /var through /private/var. Match the repository's canonical
  // root while retaining the original unique user-data path for final cleanup.
  projectDirectory = await fs.realpath(projectDirectory);
  await clickButton("添加项目");
  await until(
    () =>
      inRenderer(
        '!!document.querySelector(\'.dialog button[aria-label="选择项目目录"]\') && document.querySelectorAll(".dialog .studio-form input").length === 1',
      ),
    Boolean,
    "packaged project form has a directory picker, not a path text field",
  );
  await clickButton("返回", 'document.querySelector(".dialog")');
  const project = await studioRequest("/projects", "POST", {
    name: "打包实机验收项目",
    root_path: projectDirectory,
  });
  assert.equal(project.is_git_repo, false);
  const room = await studioRequest(`/projects/${project.id}/rooms`, "POST", {
    title: "打包实机验收室",
  });
  await evaluate(
    `new Promise(resolve=>{const contents=${windowExpression}.webContents;contents.once("did-finish-load",()=>resolve(true));contents.reload();})`,
  );
  await until(
    () => inRenderer('document.querySelector(".v3-sidebar-tree")?.textContent'),
    (text) => text?.includes("打包实机验收项目"),
    "project visible through real Query client",
  );
  await inRenderer(
    `(()=>{const project=[...document.querySelectorAll('.project-name')].find(button=>button.textContent.trim()==='打包实机验收项目');if(project.getAttribute('aria-expanded')==='false')project.click();return true;})()`,
  );
  await until(
    () => inRenderer('document.querySelector(".v3-sidebar-tree")?.textContent'),
    (text) => text?.includes("打包实机验收室"),
    "room visible through real Query client",
  );
  await clickButton("打包实机验收室");
  const note = "无模型调用的打包实机检查记录";
  await studioRequest(`/rooms/${room.id}/messages`, "POST", {
    content_markdown: note,
    agent_ids: [],
    mention_all: false,
    no_file_edit_requested: true,
  });
  const messages = (await studioRequest(`/rooms/${room.id}/messages`)).messages;
  assert.equal(
    messages.filter(
      (message) =>
        message.content_markdown === note && message.sender_kind === "user",
    ).length,
    1,
  );
  assert.equal(
    messages.filter((message) => message.sender_kind === "agent").length,
    0,
    "plain note must not call a model",
  );
  await until(
    () => inRenderer('document.querySelector(".studio-timeline")?.textContent'),
    (text) => text?.includes(note),
    "persisted plain note visible in Studio",
  );
  report.checks.push({
    name: "packaged directory picker renders; real Studio API creates an isolated non-Git project and the UI displays a persisted no-mention note",
    projectID: project.id,
    roomID: room.id,
    agentMessages: 0,
  });
  await clickButton("智能体");
  await until(
    () =>
      inRenderer('document.querySelectorAll(".studio-agent-config").length'),
    (count) => count === 3,
    "real agent catalog cards",
  );
  const catalog = await studioRequest("/agents/catalog");
  assert.equal(catalog.agents.length, 3);
  const marker = path.join(projectDirectory, "daemon-pids.json");
  const program = `const fs=require("node:fs"),{spawn}=require("node:child_process");const child=spawn(process.execPath,["-e","setInterval(()=>{},1000)",${JSON.stringify(daemonTag)}],{stdio:"ignore"});process.on("SIGTERM",()=>{child.once("exit",()=>process.exit(0));child.kill("SIGTERM");});fs.writeFileSync(${JSON.stringify(marker)},JSON.stringify({parent:process.pid,child:child.pid}));setInterval(()=>{},1000);`;
  const service = await studioRequest("/background-services", "POST", {
    name: "打包实机后台验收",
    command: process.execPath,
    args: ["-e", program, daemonTag],
    working_dir: projectDirectory,
    port_hint: 0,
  });
  await until(
    () => inRenderer('document.querySelector(".daemon-list")?.textContent'),
    (text) => text?.includes(service.name),
    "registered real background service",
  );
  await clickButton(
    "启动服务",
    '[...document.querySelectorAll(".daemon-row")].find(row=>row.textContent.includes("打包实机后台验收"))',
  );
  const running = await until(
    () => studioRequest(`/background-services/${service.id}`),
    (value) => value.status === "running" && value.pid > 0,
    "real managed Node process",
  );
  const tree = await until(
    async () => JSON.parse(await fs.readFile(marker, "utf8")),
    (value) => value.parent === running.pid,
    "real Node descendant",
  );
  await clickButton(
    "关闭进程",
    '[...document.querySelectorAll(".daemon-row")].find(row=>row.textContent.includes("打包实机后台验收"))',
  );
  await until(
    () => inRenderer('!!document.querySelector(".confirm-dialog")'),
    Boolean,
    "real stop confirmation",
  );
  await clickButton("关闭进程", 'document.querySelector(".confirm-dialog")');
  await until(
    () => studioRequest(`/background-services/${service.id}`),
    (value) => value.status === "stopped" && value.pid === 0,
    "managed Node stopped",
  );
  await until(
    async () => [tree.parent, tree.child].every(processGone),
    Boolean,
    "real Node tree reaped",
  );
  await studioRequest(`/background-services/${service.id}`, "DELETE");
  report.checks.push({
    name: "real catalog and UI-confirmed harmless Node service start/stop reap its complete process tree",
    catalog: catalog.agents.map(({ agent_type, available, version }) => ({
      agent_type,
      available,
      version,
    })),
    processTree: tree,
  });
  await clickButton("用量");
  await until(
    () => inRenderer('document.querySelectorAll(".monitor-kpi").length'),
    (count) => count === 4,
    "real monitoring panel",
  );
  const overview = await studioRequest("/usage/overview");
  assert.equal(
    overview.total_tokens,
    0,
    "no-model smoke must not create usage",
  );
  assert.ok(
    await inRenderer(
      'document.querySelector(".monitor-page").textContent.includes("上下文占用未知")&&!document.querySelector(".monitor-page progress")',
    ),
  );
  report.checks.push({
    name: "real read-only monitoring exposes unknown context/quota without fabricated usage",
    totalTokens: overview.total_tokens,
  });
  for (const viewport of [
    { width: 1440, height: 960, label: "desktop" },
    { width: 390, height: 844, label: "mobile" },
  ]) {
    await setViewport(viewport.width, viewport.height);
    for (const [label, selector, filename] of [
      ["打包实机验收室", ".v3-session", "studio"],
      ["智能体", ".studio-agent-config", "agents"],
      ["用量", ".monitor-kpi", "monitor"],
    ]) {
      const hasSidebar = await inRenderer(
        '!!document.querySelector(".v3-sidebar")',
      );
      if (!hasSidebar) {
        await inRenderer(
          'document.querySelector(\'[aria-label="切换侧边栏"]\')?.click(); true',
        );
        await until(
          () => inRenderer('!!document.querySelector(".v3-sidebar")'),
          Boolean,
          "mobile sidebar opened",
        );
      }
      await clickButton(label);
      await until(
        () =>
          inRenderer(`!!document.querySelector(${JSON.stringify(selector)})`),
        Boolean,
        `${label} ${viewport.label}`,
      );
      assert.deepEqual(
        await inRenderer("({width:innerWidth,height:innerHeight})"),
        { width: viewport.width, height: viewport.height },
        `${label} exact CSS viewport`,
      );
      await until(
        () =>
          inRenderer(
            "document.documentElement.scrollWidth<=window.innerWidth+1",
          ),
        Boolean,
        `${label} has no horizontal page overflow`,
      );
      await inRenderer("window.scrollTo(0,0);true");
      await capture(`${filename}-native-${viewport.label}.png`);
    }
  }
  report.checks.push({
    name: "all three real Studio pages remain usable during Hub failure at desktop and 390px without horizontal overflow",
    viewports: [
      { width: 1440, height: 960 },
      { width: 390, height: 844 },
    ],
  });
  await setViewport(1440, 960);
}
async function observeHubStreams() {
  await ensureRendererDebugger();
  await evaluate(
    `(()=>{const webContents=${windowExpression}.webContents;globalThis.__suxuanPackagedStreams=[];webContents.debugger.on("message",(_event,method,params)=>{const streams=globalThis.__suxuanPackagedStreams;if(method==="Network.requestWillBeSent"&&new URL(params.request.url).pathname==="/api/v1/events/stream"){streams.push({id:params.requestId,url:params.request.url,authorization:params.request.headers.Authorization||params.request.headers.authorization,status:0,closed:false});}if(method==="Network.responseReceived"){const entry=streams.find(entry=>entry.id===params.requestId);if(entry)entry.status=params.response.status;}if(method==="Network.loadingFailed"||method==="Network.loadingFinished"){const entry=streams.find(entry=>entry.id===params.requestId);if(entry)entry.closed=true;}});return webContents.debugger.sendCommand("Network.enable").then(()=>true);})()`,
  );
}
async function rendererHubStream(state) {
  return evaluate(
    `(()=>{const stream=globalThis.__suxuanPackagedStreams.findLast(stream=>stream.url.startsWith(${JSON.stringify(state.hub.baseUrl + "/api/v1/events/stream")})&&stream.status===200&&stream.authorization===${JSON.stringify("Bearer " + state.hub.apiToken)}&&!stream.closed);return stream?{url:stream.url,status:stream.status,credentialMatches:true}:null;})()`,
  );
}
async function ownedDaemonProcesses() {
  const { stdout } = await runFile("ps", ["-axo", "pid=,args="]);
  return stdout.split("\n").flatMap((line) => {
    const match = line.trim().match(/^(\d+)\s+(.*)$/);
    return match && match[2].includes(daemonTag) ? [Number(match[1])] : [];
  });
}
try {
  await new Promise((resolve, reject) => {
    tcp.once("error", reject);
    tcp.listen(39192, "0.0.0.0", resolve);
  });
  await new Promise((resolve, reject) => {
    udp.once("error", reject);
    udp.bind(39191, "0.0.0.0", resolve);
  });
  // Let the OS choose the inspector port so other developer sessions are unaffected.
  let inspectorUrl;
  let logs = "";
  child = spawn(binary, ["--inspect=127.0.0.1:0", `--user-data-dir=${data}`], {
    env: { ...process.env, SUXUAN_DEV_URL: "", SUXUAN_DEV_API_TOKEN: "" },
    stdio: ["ignore", "pipe", "pipe"],
  });
  const record = (chunk) => {
    logs = (logs + chunk.toString()).slice(-16000);
    inspectorUrl ||= logs.match(/ws:\/\/127\.0\.0\.1:\d+\/[^\s]+/)?.[0];
  };
  child.stdout.on("data", record);
  child.stderr.on("data", record);
  child.once("error", (error) => {
    logs += error.message;
  });
  await until(async () => inspectorUrl, Boolean, "main inspector endpoint");
  ({ socket: debuggerSocket, evaluate } = await connectInspector(inspectorUrl));
  await until(
    () => evaluate("typeof process.mainModule?.require === 'function'"),
    Boolean,
    "Electron main module initialization",
  );
  assert.equal(
    await fs.realpath(await evaluate(`${electron}.app.getPath("userData")`)),
    await fs.realpath(data),
  );
  await until(
    () => evaluate(`${electron}.BrowserWindow.getAllWindows().length`),
    (count) => count === 1,
    "window creation",
  );
  await setViewport(1440, 960);
  const failed = await until(
    snapshot,
    (state) => state.hub.status === "failed" && state.studio.status === "ready",
    "isolated startup failure",
  );
  const info = await evaluate(
    `({visible:${windowExpression}.isVisible(),url:${windowExpression}.webContents.getURL(),pid:process.pid,packaged:${electron}.app.isPackaged})`,
  );
  assert.equal(info.visible, true);
  assert.equal(info.packaged, true);
  assert.match(failed.hub.diagnostics, /39192|address already in use/);
  await until(
    () => inRenderer("document.body.innerText"),
    (text) => text.includes("跨机服务暂不可用") && text.includes("重试启动"),
    "failure diagnostics UI",
  );
  const studioHealth = await inRenderer(
    '(async()=>{const {studio}=await window.suxuanDesktop.services.getState();const response=await fetch(studio.baseUrl+"/api/studio/v1/health",{headers:{Authorization:"Bearer "+studio.apiToken}});return {status:response.status,body:await response.json()};})()',
  );
  assert.equal(studioHealth.status, 200);
  assert.equal(studioHealth.body.code, 0);
  const studioStream = await inRenderer(
    '(async()=>{const {studio}=await window.suxuanDesktop.services.getState();const response=await fetch(studio.baseUrl+"/api/studio/v1/events",{headers:{Authorization:"Bearer "+studio.apiToken}});const reader=response.body.getReader();const first=await reader.read();await reader.cancel();return {status:response.status,heartbeat:new TextDecoder().decode(first.value)};})()',
  );
  assert.equal(studioStream.status, 200);
  assert.match(studioStream.heartbeat, /suxuan-studio heartbeat/);
  await capture("hub-failed.png");
  report.checks.push({
    name: "occupied LAN ports preserve visible window and authenticated Studio REST/SSE",
    state: sanitized(failed),
    uiOrigin: new URL(info.url).origin,
  });
  await inspectStudioPages();
  await observeHubStreams();
  await releasePorts();
  await inRenderer(
    '(()=>{const button=[...document.querySelectorAll("button")].find(button=>button.textContent.includes("重试启动"));if(!button)throw new Error("retry button missing");button.click();return true;})()',
  );
  const recovered = await until(
    snapshot,
    (state) => state.hub.status === "ready",
    "UI Hub retry",
  );
  assert.equal(recovered.studio.pid, failed.studio.pid);
  assert.equal(recovered.studio.apiToken, failed.studio.apiToken);
  await clickButton("跨机协作");
  await until(
    () => inRenderer("document.body.innerText"),
    (text) => text.includes("Hub 在线") && !text.includes("跨机服务暂不可用"),
    "Hub page hot recovery",
  );
  await until(
    () =>
      inRenderer(
        '!!document.querySelector(".tasks-page [aria-label=\\"搜索任务\\"]")',
      ),
    Boolean,
    "real Hub task page after hot recovery",
  );
  const firstStream = await until(
    () => rendererHubStream(recovered),
    Boolean,
    "first real renderer Hub SSE connection",
  );
  const node = await inRenderer(
    '(async()=>{const {hub}=await window.suxuanDesktop.services.getState();const response=await fetch(hub.baseUrl+"/api/v1/local-node",{headers:{Authorization:"Bearer "+hub.apiToken}});return {status:response.status,body:await response.json()};})()',
  );
  assert.equal(node.status, 200);
  assert.equal(node.body.code, 0);
  await capture("hub-recovered.png");
  report.checks.push({
    name: "release ports and click retry restores existing Hub page without restarting App",
    state: sanitized(recovered),
    applicationPID: info.pid,
    sse: firstStream,
  });
  // A second real crash verifies fresh credentials, independent Studio and SSE recovery.
  process.kill(recovered.hub.pid, "SIGKILL");
  await until(
    snapshot,
    (state) => state.hub.status === "failed",
    "runtime Hub crash",
  );
  await until(
    () => inRenderer("document.body.innerText"),
    (text) => text.includes("重试启动"),
    "runtime retry button",
  );
  await inRenderer(
    '[...document.querySelectorAll("button")].find(button=>button.textContent.includes("重试启动")).click()',
  );
  const restarted = await until(
    snapshot,
    (state) => state.hub.status === "ready",
    "second Hub retry",
  );
  assert.notEqual(restarted.hub.baseUrl, recovered.hub.baseUrl);
  assert.notEqual(restarted.hub.apiToken, recovered.hub.apiToken);
  assert.equal(restarted.studio.pid, failed.studio.pid);
  const reconnectedStream = await until(
    () => rendererHubStream(restarted),
    Boolean,
    "renderer reconnects actual authenticated Hub SSE",
  );
  const retiredTokenResponse = await fetch(
    `${restarted.hub.baseUrl}/api/v1/local-node`,
    { headers: { Authorization: `Bearer ${recovered.hub.apiToken}` } },
  );
  assert.equal(retiredTokenResponse.status, 401);
  report.checks.push({
    name: "runtime crash rotates port/token, retires old credential and reconnects SSE",
    state: sanitized(restarted),
    oldTokenStatus: retiredTokenResponse.status,
    sse: reconnectedStream,
  });
  report.passed = true;
} catch (error) {
  report.passed = false;
  report.error = error.message;
  failure = error;
  if (lastSnapshot) report.lastState = sanitized(lastSnapshot);
  throw error;
} finally {
  const cleanupErrors = [];
  const attempt = async (operation) => {
    try {
      await operation();
    } catch (error) {
      cleanupErrors.push(error.message);
    }
  };
  await attempt(async () => {
    if (!released) {
      if (tcp.listening) await new Promise((resolve) => tcp.close(resolve));
      try {
        udp.close();
      } catch (error) {
        if (error.code !== "ERR_SOCKET_DGRAM_NOT_RUNNING") throw error;
      }
    }
  });
  await attempt(async () => {
    if (evaluate) {
      await until(
        () => evaluate("typeof process.mainModule?.require === 'function'"),
        Boolean,
        "main module for cleanup",
        5000,
      );
      await evaluate(`${electron}.app.quit(); true`);
    }
  });
  debuggerSocket?.close();
  if (child) {
    await attempt(async () => {
      const exited = await until(
        async () => child.exitCode !== null || child.signalCode !== null,
        Boolean,
        "App exit",
        15000,
      ).catch(() => false);
      report.cleanExit = exited;
      if (!exited) {
        child.kill("SIGKILL");
        await until(
          async () => child.exitCode !== null || child.signalCode !== null,
          Boolean,
          "App forced exit",
          3000,
        );
        throw new Error("App failed to exit cleanly");
      }
    });
  }
  // Detached Go children must be gone before deleting their sockets/data. Match
  // both this unique test directory and this package's executable resources.
  const ownedProcesses = async () => {
    const { stdout } = await runFile("ps", ["-axo", "pid=,args="]);
    const resources = path.resolve(path.dirname(binary), "../Resources");
    return stdout.split("\n").flatMap((line) => {
      const match = line.trim().match(/^(\d+)\s+(.*)$/);
      if (
        !match ||
        !match[2].includes(resources) ||
        !match[2].includes(path.basename(data)) ||
        !/\/relay-(hub|studio)(\s|$)/.test(match[2])
      )
        return [];
      return [Number(match[1])];
    });
  };
  await attempt(async () => {
    const remaining = await ownedDaemonProcesses();
    if (remaining.length) {
      cleanupErrors.push("Owned Node daemon processes survived App exit");
      for (const pid of remaining) {
        try {
          process.kill(pid, "SIGTERM");
        } catch (error) {
          if (error.code !== "ESRCH") throw error;
        }
      }
      const stopped = await until(
        ownedDaemonProcesses,
        (pids) => pids.length === 0,
        "owned Node daemon exit",
        5000,
      ).catch(() => false);
      if (!stopped) {
        for (const pid of await ownedDaemonProcesses()) {
          try {
            process.kill(pid, "SIGKILL");
          } catch (error) {
            if (error.code !== "ESRCH") throw error;
          }
        }
        await until(
          ownedDaemonProcesses,
          (pids) => pids.length === 0,
          "owned Node daemon killed",
          3000,
        );
      }
    }
    report.daemonProcessesExited = true;
  });
  await attempt(async () => {
    const remaining = await ownedProcesses();
    if (remaining.length) {
      cleanupErrors.push("Owned Go services survived App exit");
      for (const pid of remaining) process.kill(-pid, "SIGTERM");
      const stopped = await until(
        ownedProcesses,
        (pids) => pids.length === 0,
        "owned Go services exit",
        5000,
      ).catch(() => false);
      if (!stopped) {
        for (const pid of await ownedProcesses()) process.kill(-pid, "SIGKILL");
        await until(
          ownedProcesses,
          (pids) => pids.length === 0,
          "owned Go services killed",
          3000,
        );
      }
    }
    report.servicesExited = true;
    if (report.daemonProcessesExited)
      await fs.rm(data, { recursive: true, force: true });
    else {
      report.retainedDataDirectory = data;
      throw new Error(
        "Temporary data retained because an owned Node process could not be confirmed stopped",
      );
    }
  });
  report.cleanupErrors = cleanupErrors;
  report.passed =
    report.passed === true &&
    cleanupErrors.length === 0 &&
    report.cleanExit === true &&
    report.servicesExited === true &&
    report.daemonProcessesExited === true;
  await fs.writeFile(
    path.join(output, "packaged-smoke.json"),
    JSON.stringify(report, null, 2) + "\n",
  );
  if (cleanupErrors.length && !failure)
    throw new AggregateError(
      cleanupErrors.map((message) => new Error(message)),
      "Packaged smoke cleanup failed",
    );
}
console.log(
  "PASS: real packaged Studio UI/REST/SSE, isolated non-Git project/room/note, Node daemon tree, read-only monitoring, 390px layouts, LAN failure/retry, credential rotation and renderer Hub SSE recovery",
);
