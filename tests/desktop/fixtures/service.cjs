const fs = require("node:fs");
const http = require("node:http");
const { spawn } = require("node:child_process");
const net = require("node:net");
const args = process.argv.slice(2);
const value = (name) => args[args.indexOf(name) + 1];
const isHub = value("-db").endsWith("hub.db");
let token;
let received = "";
process.stdin.setEncoding("utf8");
process.stdin.on("data", (chunk) => {
  received += chunk;
  if (received.length > 4096) process.exit(2);
  const boundary = received.indexOf("\n");
  if (boundary < 0 || token) return;
  token = received.slice(0, boundary);
  if (!token || args.includes("-api-token") || process.env.SUXUAN_API_TOKEN || process.env.SUXUAN_STUDIO_API_TOKEN) process.exit(2);
  start();
});
process.stdin.on("end", () => { if (!token) process.exit(2); });
function start() {
if (isHub && process.env.FAIL_HUB_FILE && fs.existsSync(process.env.FAIL_HUB_FILE)) {
  console.error("fixture hub port conflict");
  process.exit(7);
}
const address = value("-http");

if (isHub && process.env.DESCENDANT_PID_FILE) {
  const descendant = spawn(process.execPath, ["-e", "setInterval(() => {}, 1000)"], { stdio: "ignore" });
  fs.writeFileSync(process.env.DESCENDANT_PID_FILE, String(descendant.pid));
}
const server = http.createServer((request, response) => {
  const endpoint = isHub ? "/api/v1/health" : "/api/studio/v1/health";
  if (!(isHub && request.url === endpoint) && request.headers.authorization !== `Bearer ${token}`) { response.writeHead(401); response.end(); return; }
  if (request.url === "/crash") { response.end(); setImmediate(() => process.exit(9)); return; }
  if (isHub && process.env.HEALTH_UNAVAILABLE) { response.writeHead(503); response.end(); return; }
  if (request.url === "/private") { response.end("private"); return; }
  if (request.url !== endpoint) { response.writeHead(404); response.end(); return; }
  response.setHeader("Content-Type", "application/json");
  response.end(JSON.stringify({ data: { status: "ok" } }));
});
const ipc = net.createServer((socket) => {
  let buffer = "";
  socket.on("data", (chunk) => {
    buffer += chunk;
    if (!buffer.includes("\n")) return;
    const message = JSON.parse(buffer.split("\n")[0]);
    if (isHub && process.env.IGNORE_SHUTDOWN) return;
    if (process.env.ECHO_SHUTDOWN_TOKEN) console.error(`retiring bearer ${token}`);
    socket.end(JSON.stringify({ jsonrpc: "2.0", id: message.id, result: { status: "ok" } }) + "\n");
    server.close();
    ipc.close();
  });
});
server.listen(Number(address.split(":").pop()), "127.0.0.1");
if (process.platform !== "win32" && fs.existsSync(value("-ipc"))) fs.unlinkSync(value("-ipc"));
ipc.listen(value("-ipc"));
}
