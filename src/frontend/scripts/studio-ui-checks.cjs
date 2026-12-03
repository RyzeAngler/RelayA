async function runStudioChecks(context) {
  const {
    win,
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
    getOpenedAdapterDirCount,
    setHubFailed,
  } = context;
  win.setContentSize(1440, 960);
  assert.ok(
    await evaluate(
      `document.querySelector('.v3-sidebar-brand')?.textContent.includes('Suxuan') && document.querySelector('.v3-brand-mark')?.naturalWidth > 0`,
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
    `!!document.querySelector('.v3-command-palette')`,
    "command palette shortcut",
  );
  await clickLabel("关闭");
  await input('input[aria-label="搜索项目与会话"]', "不存在的会话");
  assert.ok(
    await evaluate(
      `!document.querySelector('.v3-sidebar-tree').textContent.includes('协作开发室')`,
    ),
  );
  await input('input[aria-label="搜索项目与会话"]', "协作开发室");
  const openRoom = () => clickText("协作开发室");
  await openRoom();
  await input('input[aria-label="搜索项目与会话"]', "");
  await until(
    `document.querySelectorAll('.studio-message').length === 2`,
    "Studio fixture messages",
  );
  assert.ok(
    await evaluate(
      `!document.querySelector('.no-edit-choice') && document.querySelectorAll('.v3-content > .v3-titlebar').length === 1 && document.querySelectorAll('.v3-titlebar-center button').length === 0 && document.querySelectorAll('.v3-titlebar-actions button').length === 3 && !!document.querySelector('button[aria-label="设置主持人"]') && !document.querySelector('.v3-sidebar-tree').textContent.includes('feat/multi-agent-studio')`,
    ),
  );
  assert.ok(
    await evaluate(
      `document.querySelectorAll('.trace-box:not([open])').length === 1 && document.querySelectorAll('.trace-step').length === 4`,
    ),
  );
  await click(".trace-box > summary");
  assert.ok(await evaluate(`document.querySelector('.trace-box').open`));
  await click(".trace-box > summary");
  await clickText("会话配置");
  await until(
    `document.querySelector('.v3-config-drawer')?.textContent.includes('fixture-native-codex')`,
    "native Session ID visible in drawer",
  );
  assert.ok(
    await evaluate(
      `!['开启新会话', '会话名称', '打开终端'].some((label) => document.querySelector('.v3-config-drawer').textContent.includes(label))`,
    ),
  );
  await clickLabel("关闭");
  shortcut("J");
  await until(
    `document.querySelectorAll('.v3-terminal-pane').length === 1 && document.querySelector('.v3-terminal-host')?.dataset.phase === 'connected' && !!document.querySelector('.studio-message')`,
    "single terminal layout",
  );
  assert.deepEqual(
    await evaluate(
      `[...document.querySelectorAll('.v3-titlebar, .v3-terminal-pane-head')].map(el => el.getBoundingClientRect().height)`,
    ),
    [44, 34],
  );
  await captureThemes("tri-pane");
  await resizeDivider(context, "调整对话与终端宽度", "x");
  await clickLabel("上下二分终端");
  await until(
    `document.querySelectorAll('.v3-terminal-host[data-phase="connected"],.execution-log').length === 2`,
    "two terminal panes maximum",
  );
  await captureThemes("split-terminal");
  await resizeDivider(context, "调整上下终端高度", "y");
  await input(
    'select[aria-label="窗格 2 智能体"]',
    "room-agent-deepseek-harness",
  );
  await until(
    `document.querySelector('select[aria-label="窗格 2 智能体"]').value === 'room-agent-deepseek-harness' && document.querySelectorAll('.v3-terminal-host[data-phase="connected"],.execution-log').length === 2`,
    "independent terminal switch",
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
      `!document.querySelector('.room-composer [aria-pressed], .room-composer [role="option"]')`,
    ),
  );
  await click(chatField);
  await typeEditor(chatField, "@Co");
  await click('.room-composer [role="option"]');
  await until(
    `document.querySelector('.room-composer [contenteditable=false]')?.textContent === '@Codex'`,
    "completion inserted in draft",
  );
  win.webContents.undo();
  await until(
    `document.querySelector('.room-composer .mention-editor').textContent === '@Co'`,
    "native undo restores typed prefix",
  );
  await typeEditor(chatField, "@Co");
  await click('.room-composer [role="option"]');
  await typeEditor(chatField, "回归检查消息", false);
  await click('button[aria-label^="发送协作消息"]');
  await until(
    `document.querySelectorAll('.studio-message').length===4 && document.querySelectorAll('.v3-terminal-pane').length===2`,
    "send with panes open and peer running",
  );
  await screenshot("live-execution");
  watched.turn_status = "idle";
  inflight.status = "completed";
  inflight.seq = 5;
  api.publishStudio("message.updated", { room_id: roomID, message: inflight });
  api.publishStudio("agent.updated", { room_id: roomID });
  await click('article[aria-label="终端窗格 1"] [aria-label="重连终端"]');
  await until(
    `document.querySelector('.v3-terminal-host')?.dataset.phase==='connected'`,
    "native viewer reconnected",
  );
  await click('article[aria-label="终端窗格 2"] [aria-label="关闭终端窗格"]');
  await clickLabel("关闭终端窗格");
  await until(
    `!document.querySelector('.v3-terminal-view')`,
    "terminal rail closed",
  );
  passed(
    "Studio shortcuts, live search, 44px/34px toolbars, simultaneous chat, terminal split/drag/switch/reconnect/close (fixture WebSocket)",
  );
  const sent = api.requests.findLast(
    (request) =>
      request.route.endsWith("/plans/draft") && request.method === "POST",
  );
  assert.ok(sent.body.client_submission_id);
  assert.equal(sent.body.mentions[0].agent_id, "room-agent-codex");
  assert.equal(sent.body.mentions[0].in_leading_prefix, true);
  assert.equal(
    sent.body.encoded_text.slice(sent.body.mentions[0].end).trim(),
    "回归检查消息",
  );
  assert.ok(
    await evaluate(
      `![...document.querySelectorAll(".studio-message")].some(el => /回复操作|记入项目共识|@Antigravity 复核/.test(el.textContent))`,
    ),
  );
  await clickLabel("设置项目 界面回归项目");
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
  await clickText("智能体");
  await until(
    `document.querySelectorAll('.studio-agent-config').length===4`,
    "Studio agent catalog with built-in and external plugin adapters",
  );
  assert.ok(
    await evaluate(
      `document.querySelector('.studio-agent-grid')?.textContent.includes('Gemini CLI') && document.querySelector('.studio-agent-grid')?.textContent.includes('外置插件 v1.0.0') && document.querySelector('.studio-agent-grid')?.textContent.includes('suxuan.adapter.v1')`,
    ),
    "external adapter plugin card renders metadata and protocol",
  );
  await clickText("打开插件目录");
  assert.equal(
    getOpenedAdapterDirCount(),
    1,
    "openAdapterDirectory desktop IPC invoked",
  );
  await clickText("重新扫描");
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
  await clickText("添加后台服务");
  await clickLabel("选择启动命令");
  await clickLabel("选择工作目录");
  assert.ok(
    await evaluate(
      `document.querySelectorAll('.dialog .path-picker-value[title^="/"]').length === 2 && !document.querySelector('.dialog .path-picker-field input')`,
    ),
  );
  await clickText("返回");
  await clickText("启动服务");
  await until(
    `document.querySelector('.daemon-row')?.textContent.includes('运行中')`,
    "fixture daemon running",
  );
  await clickText("关闭进程");
  await until(
    `!!document.querySelector('.confirm-dialog')`,
    "daemon stop confirmation",
  );
  await clickExpression(
    `[...document.querySelectorAll('.confirm-dialog button')].find(el=>el.textContent.trim()==='关闭进程')`,
  );
  await until(
    `document.querySelector('.daemon-row')?.textContent.includes('已停止')&&!document.querySelector('.confirm-dialog')`,
    "fixture daemon stopped",
  );
  await until(
    `document.querySelectorAll('.external-process-row').length===2`,
    "discovered external processes",
  );
  assert.ok(
    await evaluate(
      `document.querySelector('.external-processes').textContent.includes('交互式终端进程受保护') && document.querySelector('.external-processes').textContent.includes('已运行')`,
    ),
    "discovered processes localize protection reasons and show runtime",
  );
  await clickExpression(
    `[...document.querySelectorAll('.external-process-row button')].find(el=>!el.disabled && el.textContent.trim()==='关闭进程')`,
  );
  await until(
    `!!document.querySelector('.confirm-dialog')`,
    "external process terminate confirmation",
  );
  await clickText("确认关闭进程");
  await until(
    `document.querySelectorAll('.external-process-row').length===1&&!document.querySelector('.confirm-dialog')`,
    "external orphan process terminated",
  );
  await captureThemes("agents");
  passed(
    "Studio read-only discovery and daemon controls preserve explicit stop confirmation (fixture only)",
  );
  await clickText("用量");
  await until(
    `document.querySelectorAll('.monitor-kpi').length===4`,
    "agent-scoped monitoring",
  );
  assert.ok(
    await evaluate(
      `!document.querySelector('.monitor-page progress')&&document.querySelectorAll('.context-breakdown > div').length===10&&document.querySelector('.monitor-page').textContent.includes('上下文占用未知')`,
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
    "Monitor scoped agent/type selection, unknown context/quota/timings, ten unknown categories and zero process controls",
  );
  setHubFailed();
  await until(
    `document.querySelector('.v3-services').textContent.includes('Hub 异常')`,
    "isolated Hub failure",
  );
  await openRoom();
  await until(
    `document.querySelectorAll('.studio-message').length===4`,
    "Studio remains usable with failed Hub",
  );
  await clickText("智能体");
  await until(
    `document.querySelectorAll('.studio-agent-config').length===4`,
    "Agents remain usable with failed Hub",
  );
  await clickText("用量");
  await until(
    `document.querySelectorAll('.monitor-kpi').length===4`,
    "Monitor remains usable with failed Hub",
  );
  await clickText("重试启动 Hub");
  await until(
    `document.querySelector('.v3-services').textContent.includes('Hub 在线')`,
    "Hub recovered without reloading",
  );
  passed(
    "Hub failure is isolated from all three Studio pages and retry hot-recovers (fixture IPC)",
  );
  win.setContentSize(1080, 800);
  await openRoom();
  await until(
    `document.querySelectorAll('.studio-message').length===4`,
    "compact Studio layout",
  );
  assert.ok(
    await evaluate(
      `document.documentElement.scrollWidth <= window.innerWidth + 1`,
    ),
  );
  await clickText("会话配置");
  await until(
    `!!document.querySelector('.v3-config-drawer')`,
    "compact config drawer",
  );
  win.webContents.sendInputEvent({ type: "keyDown", keyCode: "Escape" });
  win.webContents.sendInputEvent({ type: "keyUp", keyCode: "Escape" });
  await until(
    `!document.querySelector('.v3-config-drawer')`,
    "compact drawer Escape",
  );
  await screenshot("studio-compact");
  win.setContentSize(390, 844);
  await pause(300);
  assert.ok(
    await evaluate(`document.documentElement.scrollWidth<=window.innerWidth+1`),
  );
  await clickLabel("切换侧边栏");
  await clickText("智能体");
  await until(
    `document.querySelectorAll('.studio-agent-config').length===4`,
    "mobile agents",
  );
  assert.ok(
    await evaluate(`document.documentElement.scrollWidth<=window.innerWidth+1`),
  );
  await clickText("用量");
  await until(
    `document.querySelectorAll('.monitor-kpi').length===4`,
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
      `parseFloat(getComputedStyle(document.querySelector('.monitor-page .button')).transitionDuration)===0`,
    ),
    "reduced motion zeroes animated button transition",
  );
  win.webContents.debugger.detach();
  passed(
    "Studio configuration closes with Escape, 1080/390 layouts avoid page overflow, reduced motion stays still",
  );
  win.setContentSize(1440, 960);
  await click(".v3-new");
  await until(
    `!!document.querySelector('.v3-new-session .v3-agent-option input:not(:disabled)')`,
    "new session provider catalog",
  );
  await clickText("添加会话名称");
  await input(".session-title-field input", "会话创建验收");
  await click(".v3-new-session .v3-agent-option input:not(:disabled)");
  await clickText("创建会话");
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
  await click(".v3-new");
  await until(
    `document.querySelectorAll('.v3-new-session .v3-agent-option input:not(:disabled)').length>=2`,
    "first-message participants",
  );
  await click(".v3-new-session .v3-agent-option:nth-child(1) input");
  await click(".v3-new-session .v3-agent-option:nth-child(2) input");
  await captureThemes("new-session");
  win.setContentSize(390, 844);
  await pause(200);
  assert.ok(
    await evaluate("document.documentElement.scrollWidth<=window.innerWidth+1"),
  );
  await screenshot("new-session-narrow");
  win.setContentSize(1440, 960);
  await clickText("创建会话");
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
  await click('.room-composer [role="option"]');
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
      request.route.endsWith("/rooms/" + firstRoom.id + "/plans/draft") &&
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
    addressed.body.encoded_text.slice(addressed.body.mentions[0].end).trim(),
    "仅给当前成员，保留正文里的 @Antigravity。",
  );
  passed(
    "empty untitled room focuses chat; first-message address uses the assigned member ID and preserves literal body mentions",
  );
  await typeEditor(chatField, "@Co");
  await click('.room-composer [role="option"]');
  await typeEditor(chatField, " @An", false);
  await click('.room-composer [role="option"]');
  await typeEditor(chatField, "并行复核", false);
  await click('button[aria-label="发送协作消息"]');
  await until(
    `!!document.querySelector('.plan-graph')`,
    "multi-member draft graph",
  );
  await clickExpression(
    `[...document.querySelectorAll('.plan-graph [data-plan-node="n0"] button')].find(button => button.textContent.trim() === '编辑节点' || button.getAttribute('aria-label')?.includes('编辑节点'))`,
  );
  await input(".plan-node-editor .plan-task textarea", "核对项目依赖");
  await clickText("完成编辑");
  await clickText("确认执行");
  await until(
    `document.querySelector('.plan-card:has(.plan-graph) header')?.textContent.includes('执行中')`,
    "confirmed plan shows running state",
  );
  const edited = api.requests.findLast(
    (request) =>
      request.method === "PATCH" && request.route.includes("/plans/"),
  );
  assert.equal(edited.body.nodes[0].task, "核对项目依赖");
  const confirmation = api.requests.findLast((request) =>
    request.route.endsWith("/confirm"),
  );
  assert.equal(confirmation.body.revision, edited.body.revision + 1);
  passed(
    "two selected chips create a draft graph, edit is saved before confirmation (fixture)",
  );
  const { checkPlanGraph } = require("./plan-graph-ui-checks.cjs");
  await checkPlanGraph(context);
  await clickText("添加项目");
  await clickLabel("选择项目目录");
  await clickText("加载项目");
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

async function resizeDivider({ win, evaluate, until, pause }, label, axis) {
  const selector = JSON.stringify(`[role="separator"][aria-label="${label}"]`);
  const { x, y, value } = await evaluate(
    `(() => { const element = document.querySelector(${selector}); const rect = element.getBoundingClientRect(); return { x: rect.left + rect.width / 2, y: rect.top + rect.height / 2, value: element.getAttribute('aria-valuenow') }; })()`,
  );
  await until(
    `document.elementFromPoint(${x}, ${y})?.matches(${selector})`,
    `${label}: divider is hit-testable`,
  );
  const next = {
    x: x + (axis === "x" ? 60 : 0),
    y: y + (axis === "y" ? 60 : 0),
  };
  const debuggerSession = win.webContents.debugger;
  debuggerSession.attach("1.3");
  const send = (type, point, button, buttons, clickCount = 0) =>
    debuggerSession.sendCommand("Input.dispatchMouseEvent", {
      type,
      ...point,
      button,
      buttons,
      clickCount,
    });
  try {
    await send("mouseMoved", { x, y }, "none", 0);
    await send("mousePressed", { x, y }, "left", 1, 1);
    await pause(80);
    await send("mouseMoved", next, "none", 1);
    await send("mouseReleased", next, "left", 0, 1);
  } finally {
    debuggerSession.detach();
  }
  await until(
    `document.querySelector(${selector}).getAttribute('aria-valuenow') !== '${value}'`,
    label,
  );
}
module.exports = { runStudioChecks };
