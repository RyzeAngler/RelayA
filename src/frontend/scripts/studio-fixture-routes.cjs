const { randomUUID } = require("node:crypto");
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
        max_handoff_hops: 2,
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
  if (parts[0] === "rooms" && parts[2] === "sessions" && parts.length === 5) {
    const room = studio.rooms.find(
      (r) => r.id === parts[1] && r.active_session_id === parts[3],
    );
    if (!room) return send(null, 409, "会话已改变");
    if (parts[4] === "memory") {
      const ledger = (studio.memory ??= new Map());
      if (!ledger.has(parts[3])) ledger.set(parts[3], new Map());
      const records = ledger.get(parts[3]);
      if (method === "GET") return send({ entries: [...records.values()] });
      if (method === "POST") {
        const agent = studio.agents.find((agent) =>
          studio.messages.some(
            (m) =>
              m.id === body.source_message_id && m.sender_agent_id === agent.id,
          ),
        );
        const value = records.get(body.request_id) ?? {
          agent: agent?.artifact_dir ?? agent?.agent_type ?? "user",
          timestamp: new Date().toISOString(),
          content: body.content,
        };
        records.set(body.request_id, value);
        return send(value);
      }
    }
    if (parts[4] === "canvas" && method === "GET") {
      const plans = studio.plans.filter(
        (p) => p.room_id === room.id && p.session_id === parts[3],
      );
      const nodes = plans.flatMap((p) =>
        p.nodes.map((n) => ({
          id: p.id + "/" + n.id,
          execution: p.id,
          title: n.title,
          status: n.status,
          member_id: n.agent_id,
          inputs: n.input_files ?? [],
          deliveries: n.deliveries ?? [],
        })),
      );
      const edges = nodes.flatMap((n) =>
        n.inputs.flatMap((path) =>
          nodes
            .filter((other) => other.deliveries.some((r) => r.path === path))
            .map((other) => ({ from: other.id, to: n.id, path })),
        ),
      );
      return send({
        session_id: parts[3],
        revisions: Object.fromEntries(plans.map((p) => [p.id, p.revision])),
        nodes,
        edges,
      });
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
  if (parts[0] === "rooms" && parts[2] === "plans") {
    const roomID = parts[1];
    const roomPlans = studio.plans.filter((plan) => plan.room_id === roomID);
    if (method === "GET" && parts.length === 3)
      return send({ plans: roomPlans });
    if (method === "POST" && parts[3] === "draft") {
      const task = body.encoded_text.replace(/@\{[^}]+\}/g, "").trim();
      const message = {
        id: randomUUID(),
        room_id: roomID,
        seq: studio.messages.length + 1,
        sender_kind: "user",
        content_markdown: body.encoded_text,
        status: "completed",
        created_at: new Date().toISOString(),
      };
      const plan = {
        id: randomUUID(),
        room_id: roomID,
        session_id: body.session_id,
        plan_seq: roomPlans.length + 1,
        source_msg_id: message.id,
        revision: 1,
        summary: task,
        status: body.mentions.length === 1 ? "running" : "draft",
        nodes: body.mentions.map((mention, index) => ({
          id: "n" + index,
          agent_id: mention.agent_id,
          title: mention.display_name,
          task,
          depends_on: [],
          input_files: [],
          output_file: "",

          role: "analyst",
          status: "pending",
          round: 0,
        })),
      };
      studio.messages.push(message);
      studio.plans.push(plan);
      publish("message.created", { room_id: roomID });
      publish("plan.created", { room_id: roomID, plan });
      return send(plan);
    }
    const plan = roomPlans.find((item) => item.id === parts[3]);
    if (!plan) return send(null, 404, "unknown fixture plan");
    if (method === "GET" && parts[4] === "nodes" && parts[6] === "artifact") {
      const node = plan.nodes.find((entry) => entry.id === parts[5]);
      const name = query.get("path");
      const content =
        node &&
        (!name || node.deliveries?.some((ref) => ref.path === name)) &&
        studio.planArtifacts.get(name || node.output_file);
      return typeof content === "string"
        ? send({ content })
        : send(null, 404, "未找到节点产物");
    }
    if (
      method === "POST" &&
      parts[4] === "resume" &&
      body.action === "recheck"
    ) {
      const node = plan.nodes.find((n) => n.id === body.node_id);
      if (
        !node?.native_completed ||
        !body.paths?.length ||
        body.paths.some((path) => !node.candidates.includes(path))
      )
        return send(null, 409, "无法重新检查");
      node.deliveries = body.paths.map((path) => ({
        path,
        sha256: require("node:crypto")
          .createHash("sha256")
          .update(studio.planArtifacts.get(path))
          .digest("hex"),
        bytes: Buffer.byteLength(studio.planArtifacts.get(path)),
      }));
      node.output_file = node.deliveries[0].path;
      node.status = "completed";
      node.error_text = "";
      plan.status = "completed";
      plan.revision++;
      publish("plan.updated", { room_id: roomID, plan });
      return send(plan);
    }
    if (method !== "POST" || parts.length !== 5)
      return send(null, 404, "unknown fixture plan route");
    if (parts[4] === "confirm") {
      if (body.revision !== plan.revision) return send(null, 409, "草案已改变");
      if (plan.status === "running" || plan.status === "completed")
        return send(plan);
      if (plan.status !== "draft") return send(null, 409, "计划无法确认");
      plan.status = "running";
    } else if (parts[4] === "cancel") {
      if (plan.status === "canceled") return send(plan);
      if (plan.status === "completed") return send(null, 409, "计划已完成");
      plan.status = "canceled";
      for (const node of plan.nodes) {
        if (node.status !== "completed" && node.status !== "skipped") {
          node.status = "skipped";
          node.error_text = "计划已取消";
        }
      }
    } else {
      return send(null, 404, "unknown fixture plan action");
    }
    plan.revision++;
    publish(plan.status === "canceled" ? "plan.canceled" : "plan.updated", {
      room_id: roomID,
      plan,
    });
    return send(plan);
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
