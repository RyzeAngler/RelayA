const fs = require("node:fs/promises");
const http = require("node:http");
const path = require("node:path");
const { pipeline } = require("node:stream/promises");
const { createReadStream } = require("node:fs");

const contentTypes = {
  ".html": "text/html; charset=utf-8", ".js": "text/javascript; charset=utf-8",
  ".css": "text/css; charset=utf-8", ".json": "application/json; charset=utf-8",
  ".svg": "image/svg+xml", ".png": "image/png", ".jpg": "image/jpeg", ".ico": "image/x-icon",
  ".woff2": "font/woff2", ".woff": "font/woff", ".txt": "text/plain; charset=utf-8",
};
const policy = [
  "default-src 'self'", "script-src 'self'", "style-src 'self' 'unsafe-inline'",
  "img-src 'self' data: blob:", "font-src 'self' data:",
  "connect-src 'self' http://127.0.0.1:* http://localhost:* http://[::1]:* ws://127.0.0.1:*",
  "object-src 'none'", "frame-ancestors 'none'", "base-uri 'none'",
].join("; ");

function createUiServer({ rootDirectory }) {
  let server;
  let starting;
  let root;
  let origin;
  function sendError(response, status) { response.writeHead(status); response.end(); }
  async function serve(request, response) {
    response.setHeader("X-Content-Type-Options", "nosniff");
    response.setHeader("Content-Security-Policy", policy);
    if (request.headers.host !== new URL(origin).host) return sendError(response, 403);
    if (!["GET", "HEAD"].includes(request.method)) {
      response.setHeader("Allow", "GET, HEAD");
      return sendError(response, 405);
    }
    let pathname;
    try { pathname = decodeURIComponent((request.url || "").split("?")[0]); }
    catch { return sendError(response, 400); }
    if (!pathname.startsWith("/") || pathname.includes("\\") || pathname.includes("\0")
      || pathname.split("/").some((part) => part === ".." || part === ".")) return sendError(response, 403);
    const candidate = path.resolve(root, `.${pathname === "/" ? "/index.html" : pathname}`);
    if (!isWithinRoot(candidate)) return sendError(response, 403);
    try {
      const resolved = await fs.realpath(candidate);
      if (!isWithinRoot(resolved)) return sendError(response, 403);
      const stat = await fs.stat(resolved);
      if (!stat.isFile()) return sendError(response, 404);
      response.setHeader("Content-Type", contentTypes[path.extname(resolved)] || "application/octet-stream");
      response.setHeader("Content-Length", stat.size);
      response.setHeader("Cache-Control", "no-store");
      if (request.method === "HEAD") return response.end();
      await pipeline(createReadStream(resolved), response);
    } catch (error) {
      if (response.headersSent) { response.destroy(error); return; }
      if (error.code === "ENOENT" || error.code === "ENOTDIR") return sendError(response, 404);
      console.error("Suxuan UI file request failed", error);
      sendError(response, 500);
    }
  }
  function isWithinRoot(candidate) {
    const relative = path.relative(root, candidate);
    return relative !== ".." && !relative.startsWith(`..${path.sep}`) && !path.isAbsolute(relative);
  }
  return {
    start() {
      if (starting) return starting;
      starting = startServer().finally(() => { starting = undefined; });
      return starting;
    },
    async stop() {
      if (starting) await starting.catch(() => {});
      if (!server) return;
      const current = server;
      await new Promise((resolve, reject) => {
        current.close((error) => error ? reject(error) : resolve());
        current.closeAllConnections();
      });
      if (server === current) server = undefined;
    },
  };
  async function startServer() {
    if (server) return { origin, url: `${origin}/`, port: server.address().port };
    root = await fs.realpath(rootDirectory);
    const index = await fs.stat(path.join(root, "index.html"));
    if (!index.isFile()) throw new Error("Frontend index.html is unavailable");
    server = http.createServer((request, response) => {
      serve(request, response).catch((error) => {
        console.error("Suxuan UI request failed", error);
        if (!response.headersSent) sendError(response, 500);
        else response.destroy(error);
      });
    });
    try {
      await new Promise((resolve, reject) => {
        server.once("error", reject);
        server.listen(0, "127.0.0.1", resolve);
      });
    } catch (error) {
      server = undefined;
      throw error;
    }
    origin = `http://127.0.0.1:${server.address().port}`;
    return { origin, url: `${origin}/`, port: server.address().port };
  }
}

module.exports = { createUiServer };
