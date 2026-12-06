const { createHash, randomUUID } = require("node:crypto");
function studioFixtureRoutes({
  studio,
  route,
  method,
  body,
  query,
  send,
  publish,
  terminals,
}) {
  const prefix = "/api/studio/v1";
  if (!route.startsWith(prefix)) return false;
  const parts = route
    .slice(prefix.length)
    .split("/")
    .filter(Boolean)
    .map(decodeURIComponent);
  if (parts[0] === "health")
    return send({ status: "ok", service: "suxuan-studio" });
  if (parts[0] === "agents" && parts[1] === "catalog")
    return send({
      agents: studio.catalog,
      adapter_dirs: studio.adapter_dirs ?? [],
      diagnostics: studio.diagnostics ?? [],
    });
  if (parts[0] === "agents" && parts[2] === "models")
    return send({
      agent_type: parts[1],
      models: [],
      default_model: "",
      custom_allowed: true,
      reasoning_efforts: [],
      supports_fast_mode: false,
      diagnostic: "",
    });
  if (parts[0] === "projects" && parts.length === 1) {
    if (method === "POST") {
      const value = {
        id: randomUUID(),
        ...body,
        is_git_repo: false,
        git_branch: "",
        budget_limit_usd: 0,
        created_at: new Date().toISOString(),
        updated_at: new Date().toISOString(),
      };
      studio.projects.push(value);
      publish("project.updated");
      return send(value);
    }
    return send({ projects: studio.projects });
  }
  if (parts[0] === "projects" && parts.length === 2) {
    const value = studio.projects.find((item) => item.id === parts[1]);
    if (method === "PATCH") Object.assign(value, body);
    if (method === "DELETE")
      studio.projects = studio.projects.filter((item) => item !== value);
    publish("project.updated");
    return send(value);
  }
  if (parts[0] === "projects" && parts[2] === "rooms") {
    if (method === "POST") {
      const value = {
        id: randomUUID(),
        project_id: parts[1],
        title: body.title || "新会话",
        active_session_id: randomUUID(),
        always_use_host: false,
        host_agent_id: "",
        next_seq: 1,
        created_at: new Date().toISOString(),
        updated_at: new Date().toISOString(),
      };
      studio.rooms.push(value);
      for (const member of body.agents ?? []) {
        const memberID = randomUUID();
        if (member.agent_type === body.host_agent_type)
          value.host_agent_id = memberID;
        studio.agents.push({
          ...studio.agents[0],
          ...member,
          id: memberID,
          room_id: value.id,
          provider_session_id: "",
          turn_status: "idle",
        });
      }
      publish("room.updated");
      return send(value);
    }
    return send({
      rooms: studio.rooms
        .filter((item) => item.project_id === parts[1])
        .map((room) => ({
          ...room,
          member_agent_types: studio.agents
            .filter((agent) => agent.room_id === room.id)
            .map((agent) => agent.agent_type),
        })),
    });
  }
  if (parts[0] === "projects" && parts[2] === "consensus") {
    if (method === "POST") {
      const value = {
        id: randomUUID(),
        project_id: parts[1],
        ...body,
        revision: 1,
        pinned: true,
        updated_at: new Date().toISOString(),
      };
      studio.consensus.push(value);
      publish("consensus.updated", { project_id: parts[1] });
      return send(value);
    }
    return send({
      items: studio.consensus.filter((item) => item.project_id === parts[1]),
    });
  }
  if (parts[0] === "consensus") {
    const value = studio.consensus.find((item) => item.id === parts[1]);
    if (!value) return send(null, 404, "studio resource not found");
    if (method === "DELETE")
      studio.consensus = studio.consensus.filter((item) => item !== value);
    if (method === "PATCH") {
      if (body.revision !== value.revision)
        return send(null, 409, "studio resource conflict");
      Object.assign(value, body, {
        revision: value.revision + 1,
        updated_at: new Date().toISOString(),
      });
    }
    publish("consensus.updated", { project_id: value.project_id });
    return send(value);
  }
  if (parts[0] === "rooms" && parts[2] === "native-interactions") {
    const interactions = (studio.interactions ??= []);
    if (method === "GET")
      return send(interactions.filter((r) => r.room_id === parts[1]));
    if (parts[4] === "answer" && method === "POST") {
      const i = interactions.findIndex(
        (r) => r.id === parts[3] && r.room_id === parts[1],
      );
      if (i < 0) return send(null, 404, "no such request");
      interactions.splice(i, 1);
      return send(null);
    }
  }
  if (parts[0] === "rooms" && parts[2] === "sessions" && parts.length >= 5) {
    const room = studio.rooms.find(
      (r) => r.id === parts[1] && r.active_session_id === parts[3],
    );
    if (!room) return send(null, 409, "会话已改变");
    if (parts[4] === "memory") {
      const ledger = (studio.memory ??= new Map());
      if (!ledger.has(parts[3])) ledger.set(parts[3], new Map());
      const records = ledger.get(parts[3]);
      if (parts.length === 5 && method === "GET")
        return send({ entries: [...records.values()] });
      if (parts.length === 5 && method === "POST") {
        const agent = studio.agents.find((agent) =>
          studio.messages.some(
            (m) =>
              m.id === body.source_message_id && m.sender_agent_id === agent.id,
          ),
        );
        const value = records.get(body.request_id) ?? {
          id: body.request_id,
          version: 1,
          agent: agent?.artifact_dir ?? agent?.agent_type ?? "user",
          timestamp: new Date().toISOString(),
          content: body.content,
        };
        records.set(body.request_id, value);
        return send(value);
      }
      if (parts.length === 6 && (method === "PATCH" || method === "DELETE")) {
        const id = parts[5];
        const entry = records.get(id);
        if (!entry) return send(null, 404, "共享记忆不存在");
        if (entry.version !== body.expected_version)
          return send(null, 409, "这条共享记忆已修改");
        if (method === "PATCH") {
          records.set(id, {
            ...entry,
            version: entry.version + 1,
            content: body.content,
            agent: "user",
          });
        } else {
          records.delete(id);
        }
        return send({
          id,
          version: entry.version + 1,
          digest: createHash("sha256")
            .update(body.content ?? "")
            .digest("hex"),
          status: method === "PATCH" ? "edited" : "deleted",
        });
      }
    }
  }
  if (parts[0] === "rooms" && parts.length === 2) {
    const room = studio.rooms.find((item) => item.id === parts[1]);
    if (method === "DELETE")
      studio.rooms = studio.rooms.filter((item) => item !== room);
    return send({
      room,
      agents: studio.agents.filter((item) => item.room_id === parts[1]),
    });
  }
  if (parts[0] === "rooms" && parts[2] === "orchestration") {
    const room = studio.rooms.find((item) => item.id === parts[1]);
    Object.assign(room, body);
    publish("room.updated", { room_id: room.id });
    return send(room);
  }
  if (parts[0] === "rooms" && parts[2] === "runs") {
    const room_id = parts[1];
    const room = studio.rooms.find((r) => r.id === room_id);
    const runs = studio.runs.filter(
      (run) =>
        run.room_id === room_id && run.session_id === room.active_session_id,
    );
    if (parts.length === 3 && method === "GET") return send({ runs });
    if (parts.length === 3 && method === "POST") {
      const created_at = new Date().toISOString();
      const id = randomUUID();
      const message = {
        id: body.client_submission_id,
        room_id,
        seq: studio.messages.length + 1,
        sender_kind: "user",
        sender_agent_id: "",
        content_markdown: body.content_markdown,
        status: "completed",
        created_at,
        trace_steps: [],
        touched_files: [],
      };
      const turns = body.mentions.map((mention) => ({
        id: randomUUID(),
        run_id: id,
        agent_id: mention.agent_id,
        message_id: randomUUID(),
        title: message.content_markdown.replace(/@\{[^}]+\}/g, "").trim(),
        task: message.content_markdown.replace(/@\{[^}]+\}/g, "").trim(),
        status: "queued",
        outputs: body.outputs,
      }));
      const edges = [];
      // The serial handoff fixture supplies the same immutable topology as Studio.
      const handoff = /^@\{[^}]+\}\s*(.+?)，再交给\s*@\{[^}]+\}\s*(.+)$/.exec(
        message.content_markdown,
      );
      if (handoff && turns.length === 2) {
        for (const [index, turn] of turns.entries()) {
          turn.title = turn.task = handoff[index + 1].trim();
          turn.status = index === 0 ? "running" : "pending";
        }
        edges.push({ from_turn_id: turns[0].id, to_turn_id: turns[1].id });
      }
      const run = {
        id,
        room_id,
        session_id: body.session_id,
        trigger_msg_id: message.id,
        created_at,
        turns,
        edges,
      };
      studio.runs.push(run);
      studio.messages.push(
        message,
        ...turns.map((turn, i) => ({
          ...message,
          id: turn.message_id,
          seq: message.seq + i + 1,
          reply_to_message_id: message.id,
          sender_kind: "agent",
          sender_agent_id: turn.agent_id,
          content_markdown: "",
          status: "queued",
        })),
      );
      publish("run.created", { room_id, run });
      return send(run);
    }
    if (parts[4] === "turns" && parts[6] === "artifact" && method === "GET") {
      const turn = runs
        .find((r) => r.id === parts[3])
        ?.turns.find((t) => t.id === parts[5]);
      const path = query.get("path");
      const delivered = turn?.deliveries?.some((f) => f.path === path);
      const reported = turn?.reported_files?.find((f) => f.path === path);
      const content =
        (delivered || (reported && !reported.error)) &&
        studio.artifacts.get(path);
      return typeof content === "string"
        ? send({ content })
        : send(null, 404, "未找到交付文件");
    }
  }
  if (parts[0] === "rooms" && parts[2] === "messages") {
    if (method === "POST") {
      const message = {
        id: randomUUID(),
        room_id: parts[1],
        seq: studio.messages.length + 1,
        sender_kind: "user",
        sender_agent_id: "",
        content_markdown: body.content_markdown,
        trace_steps: [],
        touched_files: [],
        conflict_alert: null,
        git_diff_stat: "",
        status: "completed",
        created_at: new Date().toISOString(),
      };
      studio.messages.push(message);
      publish("message.created", { room_id: parts[1] });
      return send(message);
    }
    return send({
      messages: studio.messages.filter((item) => item.room_id === parts[1]),
    });
  }
  if (parts[0] === "rooms" && parts[2] === "agents") {
    const value = {
      ...studio.agents[0],
      ...body,
      id: randomUUID(),
      room_id: parts[1],
      provider_session_id: "",
    };
    studio.agents.push(value);
    publish("agent.updated", { room_id: parts[1] });
    return send(value);
  }
  if (parts[0] === "rooms" && parts[2] === "git-diff")
    return send({
      status: [" M src/api.ts"],
      stat: "src/api.ts | 2 +-",
      diff: "- old\n+ updated",
      truncated: false,
    });
  if (parts[0] === "rooms" && parts[2] === "cancel") {
    studio.agents.forEach((agent) => (agent.turn_status = "idle"));
    publish("agent.updated", { room_id: parts[1] });
    return send({ status: "cancelled" });
  }
  if (parts[0] === "terminals" && method === "DELETE") {
    terminals.detach(parts[1]);
    return send({ status: "closed" });
  }
  if (parts[0] === "room-agents") {
    const agent = studio.agents.find((item) => item.id === parts[1]);
    if (parts[2] === "terminal") {
      if (!agent) return send(null, 404, "studio agent not found");
      if (method === "POST") return send(terminals.open(agent));
      if (method === "DELETE") {
        terminals.close(agent.id);
        return send({ status: "closed" });
      }
    }
    if (method === "DELETE")
      studio.agents = studio.agents.filter((item) => item !== agent);
    if (parts[2] === "stop-turn") agent.turn_status = "idle";
    if (parts[2] === "new-session") {
      agent.provider_session_id = "";
      agent.last_synced_seq = studio.messages.length;
    }
    publish("agent.updated", { room_id: agent?.room_id });
    return send({ agent });
  }
  if (parts[0] === "background-services" && parts[1] === "discovered") {
    if (method === "POST" && parts[3] === "terminate") {
      const pid = Number(parts[2]);
      if (!body?.confirmed)
        return send(
          null,
          403,
          "process termination requires explicit confirmation",
        );
      const entry = studio.discovered.find(
        (item) =>
          item.pid === pid &&
          item.identity === body.identity &&
          item.can_terminate,
      );
      if (!entry)
        return send(null, 409, "process identity changed or is protected");
      studio.discovered = studio.discovered.filter((item) => item !== entry);
      return send({ pid });
    }
    return send({ processes: studio.discovered ?? [] });
  }
  if (parts[0] === "background-services" && parts.length === 1) {
    if (method === "POST") {
      const value = {
        ...body,
        id: randomUUID(),
        status: "stopped",
        pid: 0,
        pgid: 0,
        started_at: null,
        last_error: "",
        updated_at: new Date().toISOString(),
      };
      studio.services.push(value);
      publish("background_service.updated");
      return send(value);
    }
    return send({ services: studio.services });
  }
  if (parts[0] === "background-services") {
    const service = studio.services.find((item) => item.id === parts[1]);
    if (method === "DELETE")
      studio.services = studio.services.filter((item) => item !== service);
    if (parts[2]) {
      service.status = parts[2] === "stop" ? "stopped" : "running";
      service.pid = service.status === "running" ? 40123 : 0;
    }
    publish("background_service.updated");
    return send(service);
  }
  if (parts[0] === "usage" && ["overview", "refresh"].includes(parts[1]))
    return send({
      agents: studio.summaries,
      total_tokens: 330,
      observed_at: new Date().toISOString(),
    });
  if (parts[0] === "usage" && parts[1] === "agents") {
    if (parts[3] === "summary")
      return send(
        studio.summaries.find((item) => item.agent_type === parts[2]),
      );
    const kind = query.get("kind");
    const items = ["tool", "mcp", "skill", "rule"].map((capability_kind) => ({
      id: `${parts[2]}-${capability_kind}`,
      agent_type: parts[2],
      room_agent_id: `room-agent-${parts[2]}`,
      capability_kind,
      server_or_namespace: parts[2],
      name: `${parts[2]}_${capability_kind}`,
      call_count: 1,
      duration_ms: 10,
      estimated_tokens: 0,
      estimated_tokens_known: false,
    }));
    return send({
      agent_type: parts[2],
      items: items.filter((item) => !kind || item.capability_kind === kind),
    });
  }
  return send(null, 404);
}
module.exports = { studioFixtureRoutes };
