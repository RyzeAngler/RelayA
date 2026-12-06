async function runStudioChecks(context) {
  const {
    win,
    notifications,
    api,
    evaluate,
    until,
    click,
    clickText,
    clickLabel,
    clickExpression,
    input,
    screenshot,
    captureThemes,
    passed,
    pause,
    assert,
    setHubFailed,
  } = context;
  win.setContentSize(1440, 960);
  await clickLabel("切换至本机工作台");
  assert.ok(
    await evaluate(
      `document.querySelector('.workspace-switch svg text')?.textContent === 'S' && !!document.querySelector('[aria-label="本机工作台导航"]')`,
    ),
    "Suxuan brand lockup and emblem render",
  );
  const shortcut = (keyCode) => {
    const modifiers = process.platform === "darwin" ? ["meta"] : ["control"];
    win.webContents.sendInputEvent({ type: "keyDown", keyCode, modifiers });
    win.webContents.sendInputEvent({ type: "keyUp", keyCode, modifiers });
  };
  shortcut("K");
  await until(
    "!!document.querySelector('.command-palette')",
    "command palette shortcut",
  );
  await input('[aria-label="搜索命令或会话"]', "不存在的会话");
  assert.equal(
    await evaluate(
      "document.querySelectorAll('.command-results button').length",
    ),
    0,
  );
  await input('[aria-label="搜索命令或会话"]', "协作开发室");
  await click(".command-results button");
  const openRoom = async () => {
    if (await evaluate("!!document.querySelector('.proj-list [data-room]')")) {
      await clickText("协作开发室");
    } else {
      shortcut("K");
      await until(
        "!!document.querySelector('.command-palette')",
        "available room search",
      );
      await input('[aria-label="搜索命令或会话"]', "协作开发室");
      await click(".command-results button");
    }
  };
  const assertProjectListClosed = () =>
    until(
      'document.querySelector("#workspace-sidebar, .project-scrim, [aria-controls=workspace-sidebar]") === null',
      "project sidebar and controls finish closing",
    );
  await openRoom();

  await until(
    `document.querySelectorAll('.studio-message').length === 2`,
    "Studio fixture messages",
  );
  if (process.platform === "darwin") {
    assert.deepEqual(win.getWindowButtonPosition(), { x: 14, y: 14 });
    assert.ok(
      await evaluate(
        "document.querySelector('.native-macos [aria-label=切换侧边栏]').getBoundingClientRect().left >= 72",
      ),
      "sidebar control clears native macOS traffic lights",
    );
  }
  assert.ok(
    await evaluate(
      `!document.querySelector('.no-edit-choice') && document.querySelectorAll('.desktop-frame > .top-frame').length === 1 && !!document.querySelector('.top-right [aria-label="运行窗口"]') && !!document.querySelector('.top-right [aria-label="会话配置"]') && !!document.querySelector('select[aria-label="设置主持人"]') && !document.querySelector('.v3-sidebar-tree').textContent.includes('feat/multi-agent-studio')`,
    ),
  );
  assert.equal(
    await evaluate("document.querySelectorAll('.msg .trace-box').length"),
    0,
  );
  await clickLabel("会话配置");
  await until(
    "document.querySelectorAll('#configBody .member-settings-card').length >= 2",
    "members rendered from room",
  );
  assert.equal(
    await evaluate(
      `document.querySelector('select[aria-label="设置主持人"] option[value=""]').textContent`,
    ),
    "没有主持",
  );
  await screenshot("config-drawer");
  assert.ok(
    await evaluate(
      `!['开始新聊天', '会话名称', '打开终端', '分工设置', '未公开默认模型'].some((label) => document.querySelector('.studio-config-drawer').textContent.includes(label))`,
    ),
  );
  await clickLabel("关闭");
  if (
    await evaluate(
      "document.querySelector('#studio-terminal-toggle').getAttribute('aria-expanded') === 'false'",
    )
  )
    shortcut("J");
  await until(
    "document.querySelector('.v3-terminal-host')?.dataset.phase==='connected' && !!document.querySelector('.msg')",
    "native running member attached",
  );
  assert.equal(
    await evaluate(
      "document.querySelector('.run-head').getBoundingClientRect().height",
    ),
    36,
  );
  assert.equal(
    await evaluate(
      "document.querySelector('.top-frame').getBoundingClientRect().height",
    ),
    38,
  );
  assert.ok(
    await evaluate(
      "!document.querySelector('.run-head').textContent.includes('实时画面')",
    ),
  );
  await captureThemes("tri-pane");
  await click("#runSel");
  await click('[role="option"][data-value="room-agent-deepseek-harness"]');
  await until(
    "!!document.querySelector('.run-body.execution-log')",
    "streaming run window",
  );
  const roomID = api.studio.rooms[0].id;
  const watched = api.studio.agents.find(
    (agent) => agent.agent_type === "deepseek-harness",
  );
  const inflight = {
    ...api.studio.messages[1],
    id: "qa-live-run",
    created_at: new Date().toISOString(),
    touched_files: [],
    seq: 3,
    sender_agent_id: watched.id,
    content_markdown: "",
    status: "streaming",
    trace_steps: [{ type: "tool_step", name: "正在读取 fixture.txt" }],
    conflict_alert: null,
    git_diff_stat: "",
  };
  api.studio.messages.push(inflight);
  watched.turn_status = "running";
  api.publishStudio("stream.event", { room_id: roomID, message: inflight });
  api.publishStudio("agent.updated", { room_id: roomID });
  await until(
    `document.querySelector('.execution-log')?.textContent.includes('正在读取 fixture.txt')`,
    "tool event shown during active turn",
  );
  const chatField = '[contenteditable][aria-label="协作消息"]';
  async function typeEditor(selector, value, replace = true) {
    await evaluate(
      `(() => { const editor = document.querySelector(${JSON.stringify(selector)}); editor.focus(); const selection = getSelection(); selection.selectAllChildren(editor); if (!${replace}) selection.collapseToEnd(); })()`,
    );
    await win.webContents.insertText(value);
  }
  assert.ok(
    await evaluate(
      `!document.querySelector('.composer-box [aria-pressed], .composer-box [role="option"]')`,
    ),
  );
  await click(chatField);
  await typeEditor(chatField, "@Co");
  await click('.composer-box [role="option"]');
  await until(
    `document.querySelector('.composer-box [contenteditable=false]')?.textContent === '@Codex'`,
    "completion inserted in draft",
  );
  win.webContents.undo();
  await until(
    `document.querySelector('.composer-box .mention-editor').textContent === '@Co'`,
    "native undo restores typed prefix",
  );
  await typeEditor(chatField, "@Co");
  await click('.composer-box [role="option"]');
  await typeEditor(chatField, "回归检查消息", false);
  await click('button[aria-label^="发送协作消息"]');
  await until(
    `document.querySelectorAll('.studio-message').length===5 && document.querySelectorAll('.run-col').length===1`,
    "send with panes open and peer running",
  );
  await screenshot("live-execution");
  watched.turn_status = "idle";
  inflight.status = "completed";
  inflight.seq = 5;
  api.publishStudio("message.updated", { room_id: roomID, message: inflight });
  api.publishStudio("agent.updated", { room_id: roomID });
  await click("#runSel");
  await click('[role="option"][data-value="room-agent-codex"]');
  await until(
    "document.querySelector('.v3-terminal-host')?.dataset.phase==='connected'",
    "native member reattached",
  );
  await click("#btnCloseRun");
  await until("!document.querySelector('.run-col')", "run column closed");
  passed(
    "Studio shortcuts, command search, chat and member run selection (fixture WebSocket)",
  );
  const sent = api.requests.findLast(
    (request) => request.route.endsWith("/runs") && request.method === "POST",
  );
  assert.ok(sent.body.client_submission_id);
  assert.equal(sent.body.mentions[0].agent_id, "room-agent-codex");
  assert.equal(sent.body.mentions[0].in_leading_prefix, true);
  assert.equal(
    sent.body.content_markdown.slice(sent.body.mentions[0].end).trim(),
    "回归检查消息",
  );
  assert.ok(
    await evaluate(
      `![...document.querySelectorAll(".studio-message")].some(el => /回复操作|记入项目共识|@Antigravity 复核/.test(el.textContent))`,
    ),
  );
  await evaluate(
    "document.querySelector('.proj-head').dispatchEvent(new MouseEvent('contextmenu',{bubbles:true,button:2,clientX:80,clientY:120}))",
  );
  await clickText("项目设置");
  await click(".dialog details > summary");
  await clickText("添加项目共识");
  await until(
    `document.querySelectorAll('.dialog').length===2`,
    "project consensus editor",
  );
  await input(
    ".dialog:last-of-type form input[maxlength='160']",
    "已验证的共识",
  );
  await input(".dialog textarea", "通过项目设置录入。");
  await clickText("记入项目共识");
  await until(
    `document.querySelectorAll('.dialog').length===1`,
    "project consensus saved",
  );
  assert.ok(api.studio.consensus.some((item) => item.title === "已验证的共识"));
  await clickLabel("关闭");
  await screenshot("studio-desktop");
  passed(
    "Studio explicit recipient input and confirmed consensus persist through separate Studio API",
  );
  await clickLabel("智能体");
  await assertProjectListClosed();
  await until(
    `document.querySelectorAll('.studio-agent-config').length===4`,
    "Studio agent catalog with built-in and external plugin adapters",
  );
  assert.ok(
    await evaluate(
      `document.querySelector('.studio-agent-grid')?.textContent.includes('Gemini CLI') && document.querySelector('.studio-agent-grid')?.textContent.includes('检查更新')`,
    ),
    "discovered external adapter is represented by its CLI card",
  );
  await clickLabel("重新扫描本机");
  assert.ok(
    api.requests.some(
      (req) =>
        req.method === "POST" && req.route.endsWith("/agents/catalog/refresh"),
    ),
  );
  assert.ok(
    !api.requests.some(
      (req) => req.route.endsWith("/config") && req.route.includes("/agents/"),
    ),
  );
  assert.ok(
    api.requests.some(
      (req) =>
        req.method === "POST" &&
        req.route === "/api/v1/agent-detections" &&
        Array.isArray(req.body.agent_types) &&
        req.body.agent_types.length === 0,
    ),
    "scan refreshes the eligible Hub execution agents",
  );
  await captureThemes("agents");
  passed(
    "Studio CLI cards reflect discovery and isolate refresh from release checks (fixture only)",
  );
  await clickLabel("用量");
  await assertProjectListClosed();
  await until(
    `document.querySelectorAll('.monitor-kpi').length===3`,
    "agent-scoped monitoring",
  );
  assert.ok(
    await evaluate(
      `!document.querySelector('.monitor-page progress')&&!document.querySelector('.context-breakdown')&&document.querySelector('.monitor-page').textContent.includes('平均生成速度')`,
    ),
  );
  assert.ok(
    await evaluate(
      `![...document.querySelectorAll('.monitor-page button')].some(el=>/启动服务|重启进程|关闭进程/.test(el.textContent))`,
    ),
  );
  await clickExpression(
    `[...document.querySelectorAll('.monitor-agent-card')].find(el=>el.textContent.includes('Antigravity'))`,
  );
  await clickText("MCPs");
  await until(
    `document.querySelectorAll('.capability-table tbody tr').length===1&&document.querySelector('.capability-table').textContent.includes('antigravity_mcp')`,
    "agent-scoped MCP capability table",
  );
  assert.ok(
    api.requests.some(
      (request) =>
        request.route ===
        "/api/studio/v1/usage/agents/antigravity/capabilities",
    ),
  );
  await captureThemes("usage");
  passed(
    "Monitor agent and capability filters, three observed metrics and no process controls",
  );
  setHubFailed();
  await until(
    `document.querySelector('.service-banner')?.textContent.includes('跨机服务暂不可用')`,
    "isolated Hub failure",
  );
  await openRoom();
  await until(
    `document.querySelectorAll('.studio-message').length===5`,
    "Studio remains usable with failed Hub",
  );
  await clickLabel("智能体");
  await assertProjectListClosed();
  await until(
    `document.querySelectorAll('.studio-agent-config').length===4`,
    "Agents remain usable with failed Hub",
  );
  const requestsBeforeScan = api.requests.length;
  await clickLabel("重新扫描本机");
  const offlineScan = api.requests
    .slice(requestsBeforeScan)
    .filter((request) => request.method === "POST");
  assert.ok(
    offlineScan.some((request) =>
      request.route.endsWith("/agents/catalog/refresh"),
    ),
  );
  assert.ok(
    !offlineScan.some(
      (request) => request.route === "/api/v1/agent-detections",
    ),
  );
  await clickLabel("用量");
  await assertProjectListClosed();
  await until(
    `document.querySelectorAll('.monitor-kpi').length===3`,
    "Monitor remains usable with failed Hub",
  );
  await clickText("重试启动 Hub");
  await until(
    `!document.querySelector('.service-banner') && !!document.querySelector('.monitor-page')`,
    "Hub recovered without reloading",
  );
  passed(
    "Hub failure is isolated from all three Studio pages and retry hot-recovers (fixture IPC)",
  );
  win.setContentSize(1080, 800);
  await openRoom();
  await until(
    `document.querySelectorAll('.studio-message').length===5`,
    "compact Studio layout",
  );
  assert.ok(
    await evaluate(
      `document.documentElement.scrollWidth <= window.innerWidth + 1`,
    ),
  );
  await clickLabel("会话配置");
  await until(
    `!!document.querySelector('.studio-config-drawer')`,
    "compact config drawer",
  );
  win.webContents.sendInputEvent({ type: "keyDown", keyCode: "Escape" });
  win.webContents.sendInputEvent({ type: "keyUp", keyCode: "Escape" });
  await until(
    `!document.querySelector('.studio-config-drawer')`,
    "compact drawer Escape",
  );
  await screenshot("studio-compact");
  win.setContentSize(390, 844);
  await pause(300);
  assert.ok(
    await evaluate(`document.documentElement.scrollWidth<=window.innerWidth+1`),
  );
  await clickLabel("切换侧边栏");
  await clickLabel("智能体");
  await assertProjectListClosed();
  await until(
    `document.querySelectorAll('.studio-agent-config').length===4`,
    "mobile agents",
  );
  assert.ok(
    await evaluate(`document.documentElement.scrollWidth<=window.innerWidth+1`),
  );
  await clickLabel("用量");
  await assertProjectListClosed();
  await until(
    `document.querySelectorAll('.monitor-kpi').length===3`,
    "mobile monitoring",
  );
  assert.ok(
    await evaluate(`document.documentElement.scrollWidth<=window.innerWidth+1`),
  );
  win.webContents.debugger.attach("1.3");
  await win.webContents.debugger.sendCommand("Emulation.setEmulatedMedia", {
    features: [{ name: "prefers-reduced-motion", value: "reduce" }],
  });
  assert.ok(
    await evaluate(
      `parseFloat(getComputedStyle(document.querySelector('.monitor-page .btn-secondary')).transitionDuration)===0`,
    ),
    "reduced motion zeroes animated button transition",
  );
  win.webContents.debugger.detach();
  passed(
    "Studio configuration closes with Escape, 1080/390 layouts avoid page overflow, reduced motion stays still",
  );
  win.setContentSize(1440, 960);

  await openRoom();
  await until(
    '!!document.querySelector("#workspace-sidebar .proj-actions .btn-primary")',
    "chat restores its project list",
  );
  await clickLabel("新建会话");
  await until(
    `!!document.querySelector('.v3-new-session .member-row-pick:not(:disabled)')`,
    "new session provider catalog",
  );
  await input("#nsTitle", "会话创建验收");
  await click(".v3-new-session .member-row-pick:not(:disabled)");
  await click("#btnNsCreate");
  await until(
    `!document.querySelector('.v3-new-session') && document.querySelector('.v3-sidebar-tree').textContent.includes('会话创建验收')`,
    "created session selected in the sidebar",
  );
  const created = api.studio.rooms.find(
    (room) => room.title === "会话创建验收",
  );
  const writes = api.requests.filter(
    ({ route, method }) => method === "POST" && route.endsWith("/rooms"),
  );
  assert.equal(writes.length, 1);
  assert.equal(writes[0].body.agents.length, 1);
  assert.equal(
    api.studio.agents.filter((agent) => agent.room_id === created.id).length,
    1,
  );
  passed(
    "new session and initial member are submitted together (fixture only)",
  );
  await require("./file-session-ui-checks.cjs").checkFileSession(
    context,
    created,
    typeEditor,
    chatField,
  );
  await clickLabel("新建会话");
  await until(
    `document.querySelectorAll('.v3-new-session .member-row-pick:not(:disabled)').length>=2`,
    "first-message participants",
  );
  await click(".v3-new-session .member-row-pick:nth-child(1)");
  await click(".v3-new-session .member-row-pick:nth-child(2)");
  await captureThemes("new-session");
  win.setContentSize(390, 844);
  await pause(200);
  assert.ok(
    await evaluate("document.documentElement.scrollWidth<=window.innerWidth+1"),
  );
  await screenshot("new-session-narrow");
  win.setContentSize(1440, 960);

  await click("#btnNsCreate");
  await until(
    `document.activeElement.matches('${chatField}')`,
    "new empty room focuses the editor",
  );
  const firstRoom = api.studio.rooms.at(-1);
  assert.equal(firstRoom.title, "新会话");
  assert.equal(
    api.studio.messages.filter((m) => m.room_id === firstRoom.id).length,
    0,
  );
  const createRequest = api.requests.findLast(
    (r) => r.method === "POST" && r.route.endsWith("/rooms"),
  );
  assert.equal(createRequest.body.host_agent_type, "codex");
  assert.equal(createRequest.body.title, "");
  await typeEditor(chatField, "@Co");
  await click('.composer-box [role="option"]');
  await typeEditor(
    chatField,
    "仅给当前成员，保留正文里的 @Antigravity。",
    false,
  );
  await click('button[aria-label="发送协作消息"]');
  await until(
    `document.querySelector('.studio-message .message-content')?.textContent.includes('仅给当前成员')`,
    "first message received",
  );
  const addressed = api.requests.find(
    (request) =>
      request.route.endsWith("/rooms/" + firstRoom.id + "/runs") &&
      request.method === "POST",
  );
  assert.equal(addressed.body.mentions.length, 1);
  assert.equal(
    addressed.body.mentions[0].agent_id,
    api.studio.agents.find(
      (a) => a.room_id === firstRoom.id && a.agent_type === "codex",
    ).id,
  );
  assert.equal(
    addressed.body.content_markdown
      .slice(addressed.body.mentions[0].end)
      .trim(),
    "仅给当前成员，保留正文里的 @Antigravity。",
  );
  passed(
    "empty untitled room focuses chat; first-message address uses the assigned member ID and preserves literal body mentions",
  );
  await typeEditor(chatField, "@Co");
  await click('.composer-box [role="option"]');
  await typeEditor(chatField, " @An", false);
  await click('.composer-box [role="option"]');
  await typeEditor(chatField, "并行复核", false);
  await click('button[aria-label="发送协作消息"]');
  await until(
    "document.querySelector('.dependency-progress')?.textContent.includes('0/2')",
    "parallel run received",
  );
  await click(".dependency-toggle");
  await until(
    "document.querySelectorAll('[data-turn-id]').length === 2",
    "parallel turn graph",
  );
  assert.ok(
    await evaluate(
      `[...document.querySelectorAll(".dependency-turn > span")].every(el => el.textContent === "并行复核")`,
    ),
  );
  const run = api.studio.runs.findLast((r) => r.room_id === firstRoom.id);
  await click(`[data-turn-id="${run.turns[0].id}"]`);
  await until(
    `document.activeElement.id === 'message-${run.turns[0].message_id}'`,
    "turn focuses its reply",
  );
  Object.assign(run.turns[0], {
    status: "failed",
    error_text: "fixture error",
  });
  api.publishStudio("turn.updated", {
    room_id: firstRoom.id,
    turn: run.turns[0],
  });
  await until(
    "document.querySelector('.dependency-progress')?.textContent.includes('1/2') && !!document.querySelector('.dependency-turn[data-status=failed]')",
    "SSE refreshes this turn and aggregate progress",
  );
  const before = notifications.length;
  Object.assign(run.turns[1], { status: "completed" });
  api.publishStudio("turn.updated", {
    room_id: firstRoom.id,
    session_id: firstRoom.active_session_id,
    turn: run.turns[1],
  });
  await until(
    "document.querySelector('.dependency-progress')?.textContent.includes('2/2')",
    "all parallel turns settle",
  );
  assert.deepEqual(notifications.slice(before), [
    { status: "failed", title: firstRoom.title },
  ]);
  api.publishStudio("turn.updated", {
    room_id: firstRoom.id,
    session_id: firstRoom.active_session_id,
    turn: run.turns[1],
  });
  await click(".dependency-toggle");
  passed(
    "run graph opens inline, navigates to a reply and tracks parallel progress (Electron/fixture)",
  );
  await typeEditor(chatField, "@Co");
  await click('.composer-box [role="option"]');
  await typeEditor(chatField, "梳理订单字段，再交给 @An", false);
  await click('.composer-box [role="option"]');
  await typeEditor(chatField, "复核字段定义", false);
  await click('button[aria-label="发送协作消息"]');
  await until(
    "document.querySelector('.dependency-active')?.textContent.includes('Codex 执行中')",
    "serial run received",
  );
  assert.equal(
    notifications.length,
    before + 1,
    "replayed terminal update does not duplicate the notification",
  );
  const serial = api.studio.runs.findLast((r) => r.room_id === firstRoom.id);
  await clickLabel("选择运行");
  await click(`[role="option"][data-value="${run.id}"]`);
  await until(
    "document.querySelector('.dependency-progress')?.textContent.includes('2/2')",
    "run selector restores completed parallel work",
  );
  await clickLabel("选择运行");
  await click(`[role="option"][data-value="${serial.id}"]`);
  await until(
    "document.querySelector('.dependency-active')?.textContent.includes('Codex 执行中')",
    "run selector returns to the executing serial handoff",
  );
  const [producer, reviewer] = serial.turns;
  assert.deepEqual(serial.edges, [
    { from_turn_id: producer.id, to_turn_id: reviewer.id },
  ]);
  await click(".dependency-toggle");
  await until(
    "document.querySelectorAll('.dependency-track svg path[marker-end]').length === 1",
    "directed dependency arrow rendered",
  );
  assert.ok(
    await evaluate(
      `document.querySelector('[data-turn-id="${producer.id}"]').getBoundingClientRect().right < document.querySelector('[data-turn-id="${reviewer.id}"]').getBoundingClientRect().left`,
    ),
  );
  await click(`[data-turn-id="${reviewer.id}"]`);
  await until(
    `document.activeElement.id === 'message-${reviewer.message_id}'`,
    "downstream turn focuses its own reply",
  );
  await screenshot("run-dependencies");
  await click(".dependency-toggle");
  passed(
    "serial handoff renders a directed edge from the producer to the later column; downstream click focuses its exact reply (Electron/fixture)",
  );
  await clickText("添加项目");
  await clickLabel("选择项目目录");
  await click(".add-project-dialog button[type=submit]");
  await until(
    `document.querySelector('.v3-sidebar-tree').textContent.includes('PlainProject')`,
    "plain directory project in sidebar",
  );
  assert.ok(
    api.studio.projects.some(
      (project) =>
        project.root_path === "/work/PlainProject" &&
        project.is_git_repo === false,
    ),
  );
  passed(
    "add project selects a non-Git directory via the desktop bridge (fixture)",
  );
}

module.exports = { runStudioChecks };
