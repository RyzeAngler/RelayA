import assert from "node:assert/strict";
import { spawn, execFileSync } from "node:child_process";
import { randomBytes } from "node:crypto";
import { once } from "node:events";
import fs from "node:fs/promises";
import net from "node:net";
import path from "node:path";
import http from "node:http";
import { setTimeout as delay } from "node:timers/promises";
import WebSocket from "../../src/frontend/node_modules/ws/wrapper.mjs";

const [studio, codex] = process.argv.slice(2);
assert.ok(
  studio && codex,
  "Usage: node studio-codex-terminal-smoke.mjs <absolute suxuan-studio> <absolute codex>",
);
const directory = await fs.mkdtemp("/tmp/ra-codex-pty-");
const projectRoot = path.join(directory, "project");
const origin = "http://127.0.0.1:18199";
const env = {
  PATH: process.env.PATH,
  HOME: directory,
  CODEX_HOME: path.join(directory, "codex"),
  TERM: "xterm-256color",
  COLORTERM: "truecolor",
  LANG: "en_US.UTF-8",
};
const marker = "suxuanlivemarker";
const chatInput = "现在几点了？\n  请保留正文里的 @Codex。";
const nativeInput = "native submission";
const approvalInput = "Request permission for the harmless fixture command";
const receivedUserTurns = [];
let finishFirst;
let nextStep;
let denialObserved = false;
let calls = 0;
let screen = "";
let currentMessages;
let logs = "";
let child;
let socket;

async function until(check, label) {
  const stop = Date.now() + 12000;
  let last;
  while (Date.now() < stop) {
    try {
      const value = await check();
      if (value) return value;
    } catch (error) {
      last = error;
    }
    await delay(70);
  }
  throw new Error(`${label}${last ? `: ${last.message}` : ""}\n${logs}`);
}

function descendants(rootPID) {
  const rows = execFileSync("ps", ["-axo", "pid=,ppid="], { encoding: "utf8" })
    .trim()
    .split("\n")
    .map((line) => line.trim().split(/\s+/).map(Number));
  const found = new Set([rootPID]);
  for (let count = 0; count !== found.size; ) {
    count = found.size;
    for (const [pid, parent] of rows) {
      if (found.has(parent)) found.add(pid);
    }
  }
  found.delete(rootPID);
  return [...found];
}

// The installed Codex binary, app-server, TUI, PTY and Studio transports are
// real. Only the Responses API upstream is deterministic and confined to loopback.
const model = http.createServer(async (req, res) => {
  if (!req.url.endsWith("/responses")) {
    res.writeHead(404).end();
    return;
  }
  const chunks = [];
  for await (const chunk of req) chunks.push(chunk);
  const body = JSON.parse(Buffer.concat(chunks));
  const n = ++calls;
  if (n <= 3) {
    const user = body.input.findLast((item) => item.role === "user");
    receivedUserTurns.push(
      user?.content
        .filter((part) => part.type === "input_text")
        .map((part) => part.text),
    );
  }
  if (n === 4)
    denialObserved = /reject|deni|declin|interrupt/i.test(
      JSON.stringify(body.input),
    );
  const output = "msg_" + n;
  const text = n === 1 ? marker + "\n" : "nativeack";
  const item =
    n === 3
      ? {
          type: "function_call",
          name: "exec_command",
          id: "fc_approval",
          call_id: "approval-proof",
          arguments: JSON.stringify({
            cmd: "pwd",
            sandbox_permissions: "require_escalated",
            justification: "Read the temporary fixture working directory?",
          }),
        }
      : {
          id: output,
          type: "message",
          role: "assistant",
          phase: n === 1 ? "commentary" : "final_answer",
          content: [],
        };
  res.writeHead(200, { "Content-Type": "text/event-stream" });
  const event = (type, data) =>
    res.write(
      "event: " +
        type +
        "\ndata: " +
        JSON.stringify({ type, ...data }) +
        "\n\n",
    );
  event("response.created", {
    response: { id: "resp_" + n, status: "in_progress" },
  });
  event("response.output_item.added", { output_index: 0, item });
  if (n !== 3)
    event("response.output_text.delta", {
      output_index: 0,
      item_id: output,
      content_index: 0,
      delta: text,
    });
  if (n !== 3) item.content = [{ type: "output_text", text }];
  event("response.output_item.done", { output_index: 0, item });
  if (n === 1)
    nextStep = () => {
      const live = {
        id: "msg_live",
        type: "message",
        role: "assistant",
        phase: "commentary",
        content: [],
      };
      event("response.output_item.added", { output_index: 1, item: live });
      event("response.output_text.delta", {
        output_index: 1,
        item_id: live.id,
        content_index: 0,
        delta: "secondlivestep\n",
      });
      live.content = [{ type: "output_text", text: "secondlivestep\n" }];
      event("response.output_item.done", { output_index: 1, item: live });
    };
  const finish = () => {
    event("response.completed", {
      response: {
        id: "resp_" + n,
        status: "completed",
        output: [item],
        usage: { input_tokens: 9, output_tokens: 3, total_tokens: 12 },
      },
    });
    res.end();
  };
  if (n === 1) finishFirst = finish;
  else finish();
});
try {
  await fs.mkdir(projectRoot);
  await fs.mkdir(env.CODEX_HOME);
  execFileSync("git", ["init", "-q", projectRoot]);
  await new Promise((resolve) => model.listen(0, "127.0.0.1", resolve));
  env.SUXUAN_ADAPTER_CODEX_PATH = codex;
  await fs.writeFile(
    path.join(env.CODEX_HOME, "config.toml"),
    `model = "gpt-5"
model_provider = "fixture"
approval_policy = "on-request"
approvals_reviewer = "user"
sandbox_mode = "read-only"
[model_providers.fixture]
name = "Local fixture"
base_url = "http://127.0.0.1:${model.address().port}/v1"
wire_api = "responses"
requires_openai_auth = false
`,
  );
  const listener = net.createServer();
  await new Promise((resolve) => listener.listen(0, "127.0.0.1", resolve));
  const address = `127.0.0.1:${listener.address().port}`;
  await new Promise((resolve) => listener.close(resolve));
  const database = path.join(directory, "studio.db");
  const token = randomBytes(32).toString("hex");
  child = spawn(
    studio,
    [
      "-db",
      database,
      "-http",
      address,
      "-allowed-origin",
      origin,
      "-api-token-stdin",
    ],
    { env },
  );
  for (const stream of [child.stdout, child.stderr])
    stream.on("data", (data) => {
      logs = (logs + data).slice(-8000);
    });
  child.stdin.end(token + "\n");
  const api = async (route, method = "GET", body) => {
    const response = await fetch(`http://${address}/api/studio/v1${route}`, {
      method,
      headers: {
        Authorization: `Bearer ${token}`,
        Origin: origin,
        "Content-Type": "application/json",
      },
      body: body === undefined ? undefined : JSON.stringify(body),
      signal: AbortSignal.timeout(2000),
    });
    const envelope = await response.json();
    assert.equal(envelope.code, 0, `${method} ${route}: ${envelope.message}`);
    return envelope.data;
  };
  await until(
    async () => (await api("/health")).status === "ok",
    "Studio ready",
  );

  const project = await api("/projects", "POST", {
    name: "Native terminal smoke",
    root_path: projectRoot,
  });
  const room = await api(`/projects/${project.id}/rooms`, "POST", {
    title: "Resume",
    agents: [{ agent_type: "codex", display_name: "Codex" }],
  });
  const detail = () => api(`/rooms/${room.id}`);
  const [member] = (await detail()).agents;
  const messages = async () =>
    (await api(`/rooms/${room.id}/messages`)).messages;
  currentMessages = messages;
  const submitRun = (task, submissionID) => api(`/rooms/${room.id}/runs`, "POST", {
    session_id: room.active_session_id,
    content_markdown: `@{${member.id}:${member.display_name}} ${task}`,
    delivery_mode: "chat",
    client_submission_id: submissionID,
  });
  await submitRun(chatInput, "chat-input");
  await until(
    async () =>
      (await messages()).some(
        (m) => m.status === "streaming" && m.content_markdown.includes(marker),
      ),
    "live text in chat",
  );
  const nativeID = (await detail()).agents[0].provider_session_id;
  assert.ok(nativeID);
  const route = `/room-agents/${member.id}/terminal`;
  const attach = async () => {
    const opened = await api(route, "POST", { cols: 120, rows: 35 });
    assert.equal(opened.session_id, nativeID);
    let transcript = "";
    const peer = new WebSocket(`ws://${address}${opened.ws_path}`, { origin });
    socket = peer;
    peer.on("message", (data, binary) => {
      const bytes = data.toString();
      if (!binary) {
        logs += bytes;
        return;
      }
      transcript = (transcript + bytes).slice(-100000);
      if (socket === peer) screen = transcript;
      if (bytes.includes("\x1b[6n")) peer.send(Buffer.from("\x1b[1;1R"));
      if (bytes.includes("\x1b[c")) peer.send(Buffer.from("\x1b[?1;2c"));
    });
    await once(peer, "open");
    await until(
      () => transcript.includes(marker),
      "same thread history restored in native TUI",
    );
    return {
      id: opened.terminal_id,
      client: peer,
      has: (t) => transcript.includes(t),
    };
  };
  const first = await attach();
  const second = await attach();
  assert.notEqual(first.id, second.id);
  assert.equal((await detail()).agents[0].turn_status, "running");
  nextStep();
  await until(
    () => [first, second].every((v) => v.has("secondlivestep")),
    "both native windows follow the same new step before completion",
  );
  await api(`/terminals/${first.id}`, "DELETE");
  assert.equal(second.client.readyState, WebSocket.OPEN);
  second.client.terminate();
  const resumed = await attach();
  await until(
    () => resumed.has("secondlivestep"),
    "disconnected window recovers this turn's second step",
  );
  await api(`/terminals/${resumed.id}`, "DELETE");
  assert.equal((await detail()).agents[0].turn_status, "running");
  assert.equal(calls, 1);
  finishFirst();
  await until(
    async () =>
      (await messages()).some(
        (m) => m.sender_kind === "agent" && m.status === "completed",
      ),
    "chat turn completed",
  );
  await attach();
  await delay(500);
  socket.send(Buffer.from(nativeInput));
  await delay(180);
  socket.send(Buffer.from("\r"));
  await until(
    async () =>
      (await messages()).some(
        (m) => m.sender_kind === "user" && m.content_markdown === nativeInput,
      ),
    "native text entered the chat",
  );
  await until(
    async () =>
      (await messages()).some(
        (m) => m.content_markdown === "nativeack" && m.status === "completed",
      ),
    "native turn completed in chat",
  );
  assert.equal((await detail()).agents[0].provider_session_id, nativeID);
  assert.equal(calls, 2);
  const approvalRun = await submitRun(approvalInput, "approval-test");
  await until(
    async () =>
      (await messages()).some((m) =>
        m.trace_steps?.some((t) => t.name?.includes("requestApproval")),
      ),
    "native provider approval requested",
  );
  await until(
    () =>
      /Would you like to run|allow.*command|approve|Yes, proceed/i.test(screen),
    "native approval rendered",
  );
  // Esc declines the fixture request. The shell does not need any extra access.
  socket.send(Buffer.from("\x1b"));
  await until(
    async () =>
      (await messages()).filter(
        (m) =>
          m.sender_kind === "agent" &&
          !["queued", "running", "streaming"].includes(m.status),
      ).length === 3,
    "approval answered on same turn",
  );
  const finalMessages = await messages();
  assert.equal(receivedUserTurns.length, 3);
  assert.ok(receivedUserTurns[0].some((text) => text.includes(chatInput)));
  assert.deepEqual(receivedUserTurns[1], [nativeInput]);
  assert.ok(receivedUserTurns[2].some((text) => text.includes(approvalInput)));
  assert.equal(finalMessages.filter((m) => m.sender_kind === "user").length, 3);
  assert.equal(
    finalMessages.filter((m) => m.sender_kind === "agent").length,
    3,
  );
  const approvalReply = finalMessages.find(message => message.id === approvalRun.turns[0].message_id);
  assert.ok(approvalReply, "approval reply belongs to the submitted Run");
  const providerInterrupted = approvalReply.trace_steps?.some(step => step.type === "interrupted");
  if (!denialObserved && approvalReply.status !== "cancelled") {
    assert.ok(approvalReply.status === "failed" && providerInterrupted,
      "expected an interruption receipt from the provider after Esc");
    await until(() => /canceled the request to run pwd/i.test(screen.replace(/\x1b\[[0-9;?><:]*[A-Za-z]/g, "")),
      "native denial displayed for this fixture command");
  }
  const owned = descendants(child.pid);
  assert.ok(
    owned.length >= 2,
    "expected app-server and native TUI descendants",
  );
  const stopped = once(child, "exit");
  child.kill("SIGTERM");
  const [code, signal] = await Promise.race([
    stopped,
    delay(12000, null, { ref: false }).then(() => {
      throw Error("Studio failed to shut down");
    }),
  ]);
  assert.equal(code, 0, `Studio shutdown ${signal}: ${logs}`);
  await until(
    () =>
      owned.every((pid) => {
        try {
          process.kill(pid, 0);
          return false;
        } catch (e) {
          return e.code === "ESRCH";
        }
      }),
    "Studio reaps shared execution and viewer processes",
  );
  console.log(
    "PASS: actual Codex app-server/TUI with loopback model fixture; in-flight attach, disconnect, reattach, native submission, two independent viewers, native approval denial, process cleanup",
  );
} catch (err) {
  if (currentMessages)
    console.error(
      (await currentMessages().catch(() => [])).map((m) => [
        m.status,
        m.trace_steps?.at(-1)?.error,
      ]),
    );
  console.error(
    screen.replace(/\x1b\[[0-9;?><:]*[A-Za-z]/g, "").slice(-2000),
    logs.slice(-3000),
  );
  throw err;
} finally {
  socket?.terminate();
  if (child && child.exitCode === null && child.signalCode === null) {
    const stopped = once(child, "exit");
    child.kill("SIGTERM");
    const timer = setTimeout(() => child.kill("SIGKILL"), 2500);
    try {
      await stopped;
    } finally {
      clearTimeout(timer);
    }
  }
  model.closeAllConnections();
  model.close();
  await fs.rm(directory, { recursive: true, force: true });
}
