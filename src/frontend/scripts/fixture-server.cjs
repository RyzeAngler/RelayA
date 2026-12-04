const http = require("node:http");
const fs = require("node:fs");
const path = require("node:path");
const { randomUUID, createHash } = require("node:crypto");
const { createStudioFixture } = require("./studio-fixtures.cjs");
const { studioFixtureRoutes } = require("./studio-fixture-routes.cjs");
const { createFixtureTerminals } = require("./fixture-terminals.cjs");

function taskSummary(task) {
  const {
    task_id,
    title,
    sender,
    recipient,
    created_at,
    received_at,
    updated_at,
    status,
    status_group,
    revision,
  } = task;
  return {
    task_id,
    title,
    sender,
    recipient,
    created_at,
    received_at,
    updated_at,
    status,
    status_group,
    revision,
  };
}

function taskDetail(task) {
  const { title, ...detail } = task;
  return { ...detail, payload: { ...detail.payload, title } };
}

function createFixtureServer({
  fixture,
  dist = path.resolve(__dirname, "../dist"),
  token = "ui-test-token",
  studioToken = token,
  simulate = false,
  stepMs = 3000,
  studio = createStudioFixture(),
}) {
  const events = new Set();
  const studioEvents = new Set();
  const terminals = createFixtureTerminals();
  const requests = [];
  const timers = new Set();
  const media = new Map();
  let taskFailure = false;
  const originalPeers = structuredClone(fixture.connection.peers);
  const terminal = new Set(["completed", "failed", "rejected", "cancelled"]);
  function later(callback, delay) {
    const timer = setTimeout(() => {
      timers.delete(timer);
      callback();
    }, delay);
    timers.add(timer);
  }
  function transition(task, status) {
    task.status = status;
    task.status_group = terminal.has(status)
      ? status
      : ["starting", "running"].includes(status)
        ? "running"
        : "pending";
    task.revision++;
    task.updated_at = new Date().toISOString();
    const mine = task.recipient.person_id === fixture.node.person.person_id;
    task.permissions = {
      can_accept: mine && status === "pending_acceptance",
      can_reject: mine && status === "pending_acceptance",
      can_execute: mine && status === "accepted",
    };
    if (terminal.has(status)) {
      const agent = fixture.agents.items.find(
        (item) => item.current_task?.task_id === task.task_id,
      );
      if (agent)
        Object.assign(agent, { availability: "idle", current_task: null });
      publish("agent.updated");
    }
    publish("task.updated");
  }
  function refreshIdentity(patch) {
    Object.assign(fixture.settings.profile, patch);
    Object.assign(fixture.node.person, patch);
    for (const task of fixture.tasks)
      for (const role of ["sender", "recipient"]) {
        if (task[role].person_id === fixture.node.person.person_id)
          Object.assign(task[role], patch);
      }
  }
  const send = (res, data, status = 200, message) => {
    res.writeHead(status, { "Content-Type": "application/json" });
    res.end(
      JSON.stringify({
        code: status === 200 ? 0 : status,
        data,
        message:
          message ??
          (status === 409
            ? "revision conflict"
            : status === 503
              ? "暂时无法读取任务"
              : ""),
        request_id: "ui-test",
      }),
    );
  };
  const publish = (type) =>
    events.forEach((res) =>
      res.write(
        `data: ${JSON.stringify({ code: 0, data: { type, resource_id: "local", resource_type: type.split(".")[0] } })}\n\n`,
      ),
    );
  const publishStudio = (type, meta = {}) =>
    studioEvents.forEach((res) =>
      res.write(`data: ${JSON.stringify({ type, ...meta })}\n\n`),
    );
  const server = http.createServer(async (req, res) => {
    const url = new URL(req.url, "http://localhost");
    const route = url.pathname;
    if (!route.startsWith("/api/")) {
      const filename = path.join(dist, route === "/" ? "index.html" : route);
      if (!filename.startsWith(dist + path.sep) || !fs.existsSync(filename)) {
        res.writeHead(404).end();
        return;
      }
      const mime =
        {
          ".js": "text/javascript",
          ".css": "text/css",
          ".html": "text/html",
          ".png": "image/png",
          ".svg": "image/svg+xml",
        }[path.extname(filename)] || "application/octet-stream";
      res.writeHead(200, { "Content-Type": mime });
      fs.createReadStream(filename).pipe(res);
      return;
    }
    const expectedToken = route.startsWith("/api/studio/")
      ? studioToken
      : token;
    if (req.headers.authorization !== `Bearer ${expectedToken}`) {
      send(res, null, 401);
      return;
    }
    if (route.endsWith("/events/stream") || route === "/api/studio/v1/events") {
      res.writeHead(200, {
        "Content-Type": "text/event-stream",
        "Cache-Control": "no-cache",
        Connection: "keep-alive",
      });
      res.write(": connected\n\n");
      const subscribers =
        route === "/api/studio/v1/events" ? studioEvents : events;
      subscribers.add(res);
      req.on("close", () => subscribers.delete(res));
      return;
    }
    const chunks = [];
    let size = 0;
    for await (const chunk of req) {
      size += chunk.length;
      if (size > 6 * 1024 * 1024) return send(res, null, 413, "文件过大");
      chunks.push(chunk);
    }
    const raw = Buffer.concat(chunks);
    let body = null;
    try {
      if (raw.length && !route.endsWith("/avatar"))
        body = JSON.parse(raw.toString());
    } catch {
      return send(res, null, 400, "无效请求");
    }
    requests.push({
      method: req.method,
      route,
      revision: req.headers["if-match"],
      body:
        route === "/api/v1/connection"
          ? { keyLength: body?.key?.length }
          : body,
    });
    if (route.startsWith("/api/studio/v1/")) {
      studioFixtureRoutes({
        studio,
        route,
        method: req.method,
        body,
        query: url.searchParams,
        send: (data, status = 200, message) => {
          send(res, data, status, message);
          return true;
        },
        publish: publishStudio,
        terminals,
      });
      return;
    }
    if (route.endsWith("/local-node")) return send(res, fixture.node);
    if (route.endsWith("/local-agents")) {
      fixture.agents.items.forEach((agent) => {
        agent.is_default = agent.agent_id === fixture.settings.default_agent_id;
      });
      return send(res, fixture.agents);
    }
    if (route === "/api/v1/profile/avatar" && req.method === "PUT") {
      const type = req.headers["content-type"];
      if (!["image/png", "image/jpeg", "image/webp"].includes(type))
        return send(res, null, 400, "不支持的头像格式");
      const id = randomUUID();
      media.set(id, { bytes: raw, type });
      const avatar_url = `/api/v1/media/${id}`;
      refreshIdentity({ avatar_url });
      fixture.settings.revision++;
      publish("settings.updated");
      return send(res, { avatar_url });
    }
    if (route.startsWith("/api/v1/media/")) {
      const item = media.get(route.split("/").at(-1));
      if (!item) return send(res, null, 404);
      res.writeHead(200, { "Content-Type": item.type });
      return res.end(item.bytes);
    }
    if (route.endsWith("/agent-detections"))
      return send(res, {
        detection_id: "detect-1",
        status: "completed",
        results: [],
        started_at: new Date().toISOString(),
        completed_at: new Date().toISOString(),
      });
    if (route.endsWith("/settings")) {
      if (req.method === "PATCH") {
        if (req.headers["if-match"] !== `"${fixture.settings.revision}"`)
          return send(res, null, 409);
        if (body.profile) {
          refreshIdentity(body.profile);
        }
        if (body.default_agent_id)
          fixture.settings.default_agent_id = body.default_agent_id;
        if (body.storage) Object.assign(fixture.settings.storage, body.storage);
        if (body.notifications)
          Object.assign(fixture.settings.notifications, body.notifications);
        fixture.settings.revision++;
        fixture.settings.last_saved_at = new Date().toISOString();
        publish("settings.updated");
        return send(res, {
          settings: fixture.settings,
          restart_required: false,
          restart_fields: [],
        });
      }
      return send(res, fixture.settings);
    }
    if (route.endsWith("/connection")) {
      if (req.method === "PATCH") {
        if (!/^[a-fA-F0-9]{64}$/.test(body?.key ?? ""))
          return send(res, null, 400, "密钥格式无效");
        fixture.connection.enabled = true;
        fixture.connection.key_configured = true;
        const fingerprint = createHash("sha256").update(body.key).digest("hex");
        fixture.connection.key_fingerprint = `${fingerprint.slice(0, 4)}…${fingerprint.slice(-4)}`;
        fixture.connection.peers = structuredClone(originalPeers);
      }
      if (req.method === "DELETE") {
        fixture.connection.enabled = false;
        fixture.connection.key_configured = false;
        fixture.connection.peers = [];
        fixture.connection.key_fingerprint = "";
      }
      if (req.method !== "GET") {
        fixture.connection.revision++;
        publish("peer.updated");
      }
      return send(res, fixture.connection);
    }
    if (route === "/api/v1/tasks") {
      if (taskFailure) return send(res, null, 503);
      const items = fixture.tasks.filter(
        (task) =>
          (url.searchParams.get("mailbox") === "inbox"
            ? task.recipient
            : task.sender
          ).person_id === fixture.node.person.person_id,
      );
      const page = Number(url.searchParams.get("page") || 1),
        pageSize = Number(url.searchParams.get("page_size") || 20);
      return send(res, {
        items: items
          .slice((page - 1) * pageSize, page * pageSize)
          .map(taskSummary),
        pagination: {
          page,
          page_size: pageSize,
          total: items.length,
          total_pages: Math.ceil(items.length / pageSize),
          has_previous: page > 1,
          has_next: page * pageSize < items.length,
        },
      });
    }
    const taskMatch = route.match(
      /^\/api\/v1\/tasks\/([^/]+)(\/attempts|\/cancel|\/accept-and-execute)?$/,
    );
    if (taskMatch) {
      const task = fixture.tasks.find(
        (item) => item.task_id === decodeURIComponent(taskMatch[1]),
      );
      if (!task) return send(res, null, 404);
      if (simulate && req.method === "GET") {
        task.eligible_agents = fixture.agents.items.map((agent) => ({
          ...agent,
          current_task_id: agent.current_task?.task_id ?? null,
          selectable:
            agent.status === "online" && agent.availability === "idle",
          unavailable_reason:
            agent.availability === "busy"
              ? "正在执行其他任务"
              : agent.status !== "online"
                ? "不可用"
                : null,
        }));
      }
      const acceptsAndExecutes = taskMatch[2] === "/accept-and-execute";
      const executes = taskMatch[2] === "/attempts" || acceptsAndExecutes;
      if (req.method === "PATCH" || executes) {
        if (req.headers["if-match"] !== `"${task.revision}"`)
          return send(res, null, 409);
        if (simulate) {
          if (task.recipient.person_id !== fixture.node.person.person_id)
            return send(res, null, 403, "只能处理自己收到的任务");
          if (executes) {
            const agent = fixture.agents.items.find(
              (item) => item.agent_id === body?.agent_id,
            );
            if (
              task.status !==
                (acceptsAndExecutes ? "pending_acceptance" : "accepted") ||
              !agent ||
              agent.availability !== "idle" ||
              agent.status !== "online"
            )
              return send(res, null, 409, "任务或智能体状态已更新");
            if (
              !body.local_project_path?.trim() ||
              task.payload.input_files.some(
                (file) => file.availability !== "ready",
              )
            )
              return send(res, null, 400, "请先选择目录并等待输入文件就绪");
            agent.availability = "busy";
            agent.current_task = { task_id: task.task_id, title: task.title };
            task.assigned_agent_id = agent.agent_id;
            transition(task, "starting");
            publish("agent.updated");
            later(() => {
              if (task.status === "starting" && !task.cancel_requested_at)
                transition(task, "running");
            }, stepMs);
            later(() => {
              if (task.status !== "running" || task.cancel_requested_at) return;
              const status =
                task.task_id === "DEMO-011" ? "failed" : "completed";
              task.outcome =
                status === "failed"
                  ? {
                      status,
                      failure: {
                        code: "DEMO_EXECUTION_FAILED",
                        message: "模拟执行失败：用来验证错误状态与结果展示。",
                      },
                    }
                  : {
                      status,
                      summary: `${task.title}已完成。\n检查记录和结果文件已生成。`,
                      items: [
                        {
                          id: `${task.task_id}-summary`,
                          kind: "text",
                          title: "检查记录",
                          content:
                            "任务输入已核对\n执行步骤已完成\n输出结果可下载",
                          ordinal: 1,
                        },
                      ],
                      artifacts: [
                        {
                          artifact_id: `${task.task_id}-report`,
                          name: "review-report.md",
                          mime_type: "text/markdown",
                          size_bytes: 180,
                          availability: "ready",
                        },
                      ],
                    };
              transition(task, status);
            }, stepMs * 3);
            return send(res, taskDetail(task));
          }
          if (
            task.status !== "pending_acceptance" ||
            !["accepted", "rejected"].includes(body?.status)
          )
            return send(res, null, 409);
        }
        transition(task, body?.status || "running");
        if (body?.agent_id) task.assigned_agent_id = body.agent_id;
      }
      if (taskMatch[2] === "/cancel") {
        if (
          simulate &&
          (task.sender.person_id !== fixture.node.person.person_id ||
            terminal.has(task.status))
        )
          return send(res, null, 409);
        task.cancel_requested_at = new Date().toISOString();
        task.revision++;
        publish("task.updated");
        if (simulate)
          later(
            () => {
              if (!terminal.has(task.status)) transition(task, "cancelled");
            },
            Math.min(stepMs, 2000),
          );
      }
      return send(res, taskDetail(task));
    }
    if (route === "/api/v1/team/members") {
      const query = (url.searchParams.get("query") || "")
        .trim()
        .toLocaleLowerCase();
      const items = fixture.members.filter((member) =>
        [member.display_name, member.current_device?.name ?? ""].some((value) =>
          value.toLocaleLowerCase().includes(query),
        ),
      );
      const page = Math.max(1, Number(url.searchParams.get("page") || 1));
      const pageSize = Math.max(
        1,
        Number(url.searchParams.get("page_size") || 12),
      );
      return send(res, {
        items: items.slice((page - 1) * pageSize, page * pageSize),
        pagination: {
          page,
          page_size: pageSize,
          total: items.length,
          total_pages: Math.ceil(items.length / pageSize),
          has_previous: page > 1,
          has_next: page * pageSize < items.length,
        },
      });
    }
    if (route.startsWith("/api/v1/team/members/"))
      return send(
        res,
        fixture.members.find(
          (member) => member.person_id === route.split("/").at(-1),
        ) || fixture.node.person,
      );
    if (route.startsWith("/api/v1/artifacts/")) {
      res.writeHead(200, { "Content-Type": "text/markdown" });
      return res.end(
        simulate
          ? "# Suxuan 演示结果\n\n这是一份模拟任务的结果文件，用于验证下载交互。\n"
          : "Environment verified.",
      );
    }
    send(res, null, 404);
  });

  terminals.attach(server);
  return {
    server,
    events,
    studioEvents,
    studio,
    requests,
    publish,
    publishStudio,
    setTaskFailure(value) {
      taskFailure = value;
      publish("task.updated");
    },
    reset(next) {
      timers.forEach(clearTimeout);
      timers.clear();
      media.clear();
      requests.length = 0;
      Object.assign(fixture, structuredClone(next));
      Object.assign(studio, createStudioFixture());
      taskFailure = false;
    },
    async close() {
      terminals.dispose();
      timers.forEach(clearTimeout);
      timers.clear();
      events.forEach((res) => res.end());
      events.clear();
      studioEvents.forEach((res) => res.end());
      studioEvents.clear();
      await new Promise((resolve) => server.close(resolve));
    },
  };
}
module.exports = { createFixtureServer };
