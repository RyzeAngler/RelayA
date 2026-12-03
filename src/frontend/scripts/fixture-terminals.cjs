const { randomUUID } = require("node:crypto");
const { WebSocketServer } = require("ws");

function createFixtureTerminals() {
  const streams = new WebSocketServer({ noServer: true });
  const tickets = new Map();
  const connections = new Map();

  return {
    attach(server) {
      server.on("upgrade", (request, socket, head) => {
        const url = new URL(request.url, "http://localhost");
        const ticket = url.searchParams.get("ticket");
        const entry = tickets.get(ticket);
        if (
          !entry ||
          url.pathname !== entry.path ||
          request.headers.origin !== `http://127.0.0.1:${server.address().port}`
        ) {
          socket.destroy();
          return;
        }
        tickets.delete(ticket);
        streams.handleUpgrade(request, socket, head, (client) => {
          connections.set(entry.id, { agentID: entry.agent.id, client });
          client.once("close", () => {
            if (connections.get(entry.id)?.client === client)
              connections.delete(entry.id);
          });
          client.send(
            Buffer.from(
              `\x1b[1;37m${entry.agent.display_name}\x1b[0m  ·  Suxuan 终端验收\r\n\r\n工作目录 /work/Suxuan\r\n仅界面演示，未运行模型。\r\n\r\n❯ `,
            ),
          );
          client.on("message", (data, binary) => {
            if (binary) client.send(data, { binary: true });
          });
        });
      });
    },
    open(agent) {
      const id = randomUUID();
      const ticket = randomUUID();
      const path = `/api/studio/v1/terminals/${id}/ws`;
      tickets.set(ticket, { id, path, agent });
      return {
        terminal_id: id,
        ws_path: `${path}?ticket=${ticket}`,
        command: agent.agent_type,
        session_id: agent.provider_session_id,
      };
    },
    detach(id) {
      for (const [ticket, entry] of tickets)
        if (entry.id === id) tickets.delete(ticket);
      connections.get(id)?.client.close(1000);
    },
    close(agentID) {
      for (const [ticket, entry] of tickets) {
        if (entry.agent.id === agentID) tickets.delete(ticket);
      }
      for (const entry of connections.values()) {
        if (entry.agentID === agentID) entry.client.close(1000);
      }
    },
    dispose() {
      for (const client of streams.clients) client.terminate();
      tickets.clear();
      streams.close();
    },
  };
}

module.exports = { createFixtureTerminals };
