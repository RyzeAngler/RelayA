const { app, BrowserWindow, ipcMain } = require("electron");
const { createFixtureServer } = require("./fixture-server.cjs");
const fs = require("node:fs");
const path = require("node:path");
const assert = require("node:assert/strict");
const fixture = structuredClone(require("./fixtures.json"));
const pendingTask = structuredClone(
  fixture.tasks.find((task) => task.status === "pending_acceptance"),
);
const output = path.resolve(
  __dirname,
  "../../../docs/design/2026-11-15/implementation",
);
const checks = [];
const errors = [];
let win;
fs.mkdirSync(output, { recursive: true });
app.commandLine.appendSwitch("force-device-scale-factor", "1");
app.disableHardwareAcceleration();
const api = createFixtureServer({ fixture });
const { server, events, requests, publish } = api;
const pause = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const evaluate = (code) => win.webContents.executeJavaScript(code, true);
async function until(code, label, timeout = 12000) {
  const start = Date.now();
  while (Date.now() - start < timeout) {
    if (await evaluate(code)) return;
    await pause(75);
  }
  throw new Error(`Timed out: ${label}`);
}
async function clickExpression(expression) {
  await pause(300);
  await evaluate(
    `(() => { const el = ${expression}; if (!el) throw Error('Missing click target'); el.scrollIntoView({block:'center',behavior:'instant'}); })()`,
  );
  await pause(200);
  const box = await evaluate(
    `(() => { const el = ${expression}; const r=el.getBoundingClientRect(); return {x:Math.round(r.x+r.width/2),y:Math.round(r.y+r.height/2)}; })()`,
  );
  await until(
    `(() => { const el=${expression}; return el.contains(document.elementFromPoint(${box.x},${box.y})); })()`,
    "click target is unobscured",
  );
  win.webContents.sendInputEvent({ type: "mouseMove", ...box });
  win.webContents.sendInputEvent({
    type: "mouseDown",
    button: "left",
    clickCount: 1,
    ...box,
  });
  win.webContents.sendInputEvent({
    type: "mouseUp",
    button: "left",
    clickCount: 1,
    ...box,
  });
  await pause(250);
}
const click = (selector) =>
  clickExpression(`document.querySelector(${JSON.stringify(selector)})`);
const clickLabel = (label) => click(`[aria-label=${JSON.stringify(label)}]`);
const clickText = (text) =>
  clickExpression(
    `[...document.querySelectorAll('button,[role="menuitem"]')].find(el=>el.textContent.trim()===${JSON.stringify(text)}&&el.getBoundingClientRect().width)`,
  );
async function input(selector, value) {
  await evaluate(
    `(() => {const el=document.querySelector(${JSON.stringify(selector)});const proto=el.tagName==='SELECT'?HTMLSelectElement.prototype:HTMLInputElement.prototype;Object.getOwnPropertyDescriptor(proto,'value').set.call(el,${JSON.stringify(value)});el.dispatchEvent(new Event(el.tagName==='SELECT'?'change':'input',{bubbles:true}));})()`,
  );
  await pause(120);
}
async function screenshot(name) {
  await until(
    `!document.querySelector('[data-sonner-toast]')`,
    "transient notifications cleared",
  );
  await pause(400);
  await evaluate("window.scrollTo(0,0)");
  await pause(200);
  fs.writeFileSync(
    path.join(output, `${name}.png`),
    (await win.webContents.capturePage()).toPNG(),
  );
}
function passed(name) {
  checks.push(name);
  console.log(`PASS ${name}`);
}
async function openSettings() {
  await clickLabel("账户菜单");
  await clickText("设置");
  await until(`!!document.querySelector('#network-key')`, "settings");
}
async function run() {
  await app.whenReady();
  app.dock?.hide();
  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  ipcMain.handle("relaya:select-project-directory", () => "/work/RelayA");
  win = new BrowserWindow({
    width: 1440,
    height: 1024,
    useContentSize: true,
    show: false,
    webPreferences: {
      preload: path.resolve(__dirname, "../../../desktop/preload.cjs"),
      contextIsolation: true,
      sandbox: true,
      backgroundThrottling: false,
      additionalArguments: ["--relaya-api-token=ui-test-token"],
    },
  });
  win.webContents.on("console-message", (event) => {
    if (event.level === "error") errors.push(event.message);
  });
  win.webContents.on("render-process-gone", (_event, details) =>
    errors.push(JSON.stringify(details)),
  );
  await win.loadURL(`http://127.0.0.1:${server.address().port}/`);
  await until(
    `document.querySelectorAll('.task-card').length===4`,
    "four real API task cards",
  );
  await input('[aria-label="搜索任务"]', "部署");
  assert.equal(
    await evaluate(`document.querySelectorAll('.task-card').length`),
    1,
  );
  await input('[aria-label="搜索任务"]', "不存在的任务");
  assert.ok(await evaluate(`!!document.querySelector('.empty-state')`));
  await input('[aria-label="搜索任务"]', "");
  await input('[aria-label="任务范围"]', "sent");
  assert.equal(
    await evaluate(`document.querySelectorAll('.task-card').length`),
    2,
  );
  await input('[aria-label="任务范围"]', "all");
  await clickExpression(
    `[...document.querySelectorAll('.filter-button')].find(el=>el.textContent.startsWith('待接受'))`,
  );
  assert.equal(
    await evaluate(`document.querySelectorAll('.task-card').length`),
    1,
  );
  await clickText("全部");
  await clickLabel("任务排序");
  await clickText("最近更新");
  await clickLabel("任务排序");
  await clickText("创建时间");
  passed("task search, empty results, mailbox and lifecycle filters");
  await clickExpression(
    `[...document.querySelectorAll('.task-heading')].find(el=>el.textContent.includes('发布版本审查'))`,
  );
  await until(
    `!!document.querySelector('input[aria-label="本机项目目录"]')`,
    "execution controls",
  );
  await clickLabel("选择项目目录");
  await input('select[aria-label="执行智能体"]', "a_claude");
  await clickLabel("收起任务");
  await clickExpression(
    `[...document.querySelectorAll('.task-heading')].find(el=>el.textContent.includes('更新部署文档'))`,
  );
  await clickExpression(
    `[...document.querySelectorAll('.task-heading')].find(el=>el.textContent.includes('发布版本审查'))`,
  );
  await until(
    `document.querySelector('input[aria-label="本机项目目录"]')?.value==='/work/RelayA'&&document.querySelector('select[aria-label="执行智能体"]')?.value==='a_claude'`,
    "per-task draft restoration",
  );
  passed("task draft survives task switching");
  const primary = await evaluate(
    `(() => { const r=document.querySelector('.task-card.expanded .button-primary').getBoundingClientRect(); return {x:Math.round(r.x+r.width/2),y:Math.round(r.y+r.height/2)}; })()`,
  );
  win.webContents.sendInputEvent({ type: "mouseMove", ...primary });
  win.webContents.sendInputEvent({
    type: "mouseDown",
    button: "left",
    clickCount: 1,
    ...primary,
  });
  await pause(180);
  assert.ok(
    await evaluate(
      `Math.abs(new DOMMatrix(getComputedStyle(document.querySelector('.task-card.expanded .button-primary')).transform).a-0.97)<0.005`,
    ),
    "pressed button scales even while hovered",
  );
  win.webContents.sendInputEvent({ type: "mouseMove", x: 5, y: 5 });
  win.webContents.sendInputEvent({
    type: "mouseUp",
    button: "left",
    clickCount: 1,
    x: 5,
    y: 5,
  });
  passed("pointer press animation has precedence over hover");
  await screenshot("workbench-desktop");
  await clickLabel("查看协作关系");
  await until(
    `document.querySelectorAll('.react-flow__node').length===3`,
    "current task relationship graph",
  );
  assert.equal(
    await evaluate(`document.querySelector('.network-depth select').value`),
    "1",
  );
  assert.ok(
    await evaluate(
      `!document.querySelector('.network-toolbar strong,.network-footer strong') && !!document.querySelector('.relationship-node.central strong')`,
    ),
    "current task name appears only in its node",
  );
  await input(".network-depth select", "2");
  await until(
    `document.querySelectorAll('.react-flow__node').length>3`,
    "related tasks explicitly expanded",
  );
  await until(
    `(() => { const canvas=document.querySelector('.network-canvas').getBoundingClientRect(); return [...document.querySelectorAll('.react-flow__node')].every(node=>{const r=node.getBoundingClientRect();return r.left>=canvas.left && r.right<=canvas.right && r.top>=canvas.top && r.bottom<=canvas.bottom;}); })()`,
    "expanded nodes automatically fit the canvas",
  );
  await click(".react-flow__controls-zoomout");
  const graphTransform = await evaluate(
    `document.querySelector('.react-flow__viewport').style.transform`,
  );

  assert.deepEqual(
    await evaluate(
      `[...document.querySelectorAll('.network-depth select option')].map(el=>el.textContent)`,
    ),
    ["当前任务", "关联任务"],
  );
  assert.ok(
    await evaluate(`!document.querySelector('[aria-label="返回上一个中心"]')`),
  );
  await evaluate(
    `document.querySelector('.react-flow__node[data-id="task:RA-042"]').dispatchEvent(new MouseEvent('dblclick',{bubbles:true}))`,
  );
  await pause(120);
  assert.ok(
    await evaluate(`!document.querySelector('[aria-label="返回上一个中心"]')`),
    "recentering the current node creates no history",
  );
  await until(
    `document.querySelectorAll('.relationship-flow-dot').length > 0`,
    "moving edge dots",
  );
  assert.ok(
    await evaluate(
      `[...document.querySelectorAll('.react-flow__edge-path')].every(el=>el.getAttribute('marker-end')?.includes('url('))`,
    ),
  );
  const dotPosition = `(() => { const matrix=document.querySelector('.relationship-flow-dot').getCTM(); return {x:matrix.e,y:matrix.f}; })()`;
  const dotStart = await evaluate(dotPosition);
  await pause(450);
  const dotEnd = await evaluate(dotPosition);
  assert.ok(
    Math.hypot(dotEnd.x - dotStart.x, dotEnd.y - dotStart.y) > 3,
    "SVG dot moves along the edge",
  );
  const taskNode = '.react-flow__node[data-id="task:RA-043"]';
  const taskPoint = await evaluate(
    `(() => {const r=document.querySelector('${taskNode}').getBoundingClientRect(); return {x:Math.round(r.x+r.width/2),y:Math.round(r.y+r.height/2)};})()`,
  );
  win.webContents.sendInputEvent({ type: "mouseMove", ...taskPoint });
  await until(
    `document.querySelectorAll('.highlighted-edge').length===2 && document.querySelectorAll('.dimmed-edge').length>0`,
    "hover highlights both task roles",
  );
  assert.equal(
    await evaluate(
      `document.querySelector('.react-flow__viewport').style.transform`,
    ),
    graphTransform,
    "hover preserves user zoom",
  );
  assert.equal(
    await evaluate(
      `getComputedStyle(document.querySelector('.highlighted-edge .react-flow__edge-path')).strokeWidth`,
    ),
    "2px",
  );
  win.webContents.sendInputEvent({ type: "mouseMove", x: 5, y: 5 });
  await until(
    `!document.querySelector('.highlighted-edge,.dimmed-edge')`,
    "hover clears",
  );
  await click(taskNode);
  assert.equal(
    await evaluate(
      `document.querySelector('.network-footer strong').textContent`,
    ),
    await evaluate(`document.querySelector('${taskNode} strong').textContent`),
  );
  win.webContents.sendInputEvent({ type: "mouseMove", x: 5, y: 5 });
  await until(
    `document.querySelectorAll('.highlighted-edge').length===2`,
    "selection keeps its task path",
  );
  assert.equal(
    await evaluate(
      `document.querySelector('.react-flow__viewport').style.transform`,
    ),
    graphTransform,
    "selection preserves user zoom",
  );
  await input(".network-depth select", "1");
  await until(
    `document.querySelectorAll('.react-flow__node').length===3 && !document.querySelector('.highlighted-edge,.dimmed-edge')`,
    "scope removes stale selection",
  );
  await input(".network-depth select", "2");
  await until(
    `document.querySelectorAll('.react-flow__node').length>3`,
    "expanded task scope restored",
  );
  await click('.react-flow__node[data-id="task:RA-045"]');
  win.webContents.sendInputEvent({ type: "mouseMove", x: 5, y: 5 });
  assert.equal(
    await evaluate(
      `document.querySelector('.react-flow__edge[data-id="RA-045:sender"]').getAttribute('aria-label')`,
    ),
    "Edge from person:p_wang to task:RA-045",
  );
  await evaluate(
    `document.querySelector('.react-flow__pane').dispatchEvent(new MouseEvent('click',{bubbles:true}))`,
  );
  await until(
    `!document.querySelector('.highlighted-edge,.dimmed-edge')`,
    "pane clears selection",
  );
  win.webContents.debugger.attach("1.3");
  await win.webContents.debugger.sendCommand("Emulation.setEmulatedMedia", {
    features: [{ name: "prefers-reduced-motion", value: "reduce" }],
  });
  assert.equal(
    await evaluate(
      `getComputedStyle(document.querySelector('.relationship-flow-dot')).display`,
    ),
    "none",
  );
  assert.ok(
    await evaluate(
      `[...document.querySelectorAll('.react-flow__edge-path')].every(el=>!!el.getAttribute('marker-end'))`,
    ),
  );
  await win.webContents.debugger.sendCommand("Emulation.setEmulatedMedia", {
    features: [],
  });
  win.webContents.debugger.detach();
  passed(
    "network dots move with end arrows, hover and selection highlight task paths, scope and pane clear focus, reduced motion hides dots",
  );
  await click('.react-flow__node[data-id="task:RA-043"]');
  await clickText("以此为中心");
  await until(
    `!!document.querySelector('.react-flow__node[data-id="task:RA-043"] .central')`,
    "new network center",
  );
  assert.equal(
    await evaluate(`document.querySelector('.network-depth select').value`),
    "1",
  );
  assert.equal(
    await evaluate(`document.querySelectorAll('.react-flow__node').length`),
    3,
  );
  assert.ok(
    await evaluate(
      `document.querySelector('[aria-label="返回上一个中心"]')?.disabled === false`,
    ),
  );
  await clickLabel("返回上一个中心");
  await until(
    `!!document.querySelector('.react-flow__node[data-id="task:RA-042"] .central') && !document.querySelector('[aria-label="返回上一个中心"]') && document.querySelectorAll('.react-flow__node').length===3`,
    "last history entry returns and hides control",
  );
  passed(
    "network back control appears only for actual center history and hides when exhausted",
  );
  await screenshot("network-desktop");
  assert.ok(
    await evaluate(
      `new DOMMatrix(getComputedStyle(document.querySelector('.react-flow__viewport')).transform).a >= 0.7`,
    ),
    "small graph remains readable at fit view",
  );
  await input(".network-depth select", "2");
  await clickLabel("显示关联清单");
  assert.ok(
    await evaluate(`document.querySelectorAll('.network-list-row').length>3`),
  );
  await input('[aria-label="查找网络节点"]', "林远");
  assert.equal(
    await evaluate(`document.querySelectorAll('.network-list-row').length`),
    1,
  );
  await input('[aria-label="查找网络节点"]', "");
  await clickLabel("关闭");
  await until(`!document.querySelector('.network-dialog')`, "graph close");
  const focusAfterGraph = await evaluate(
    `document.activeElement?.getAttribute('aria-label')`,
  );
  assert.equal(focusAfterGraph, "查看协作关系");
  passed("relationship graph and list close with focus restored");
  await clickLabel("查看协作关系");
  await until(
    `document.querySelectorAll('.react-flow__node').length===3 && document.querySelector('.network-depth select')?.value==='1'`,
    "reopened task resets range and graph view",
  );
  assert.ok(
    await evaluate(
      `!document.querySelector('.network-list,.network-toolbar strong,.network-footer strong')`,
    ),
  );
  await clickLabel("关闭");
  await until(
    `!document.querySelector('.network-dialog')`,
    "reopened graph closes",
  );
  passed(
    "task network opens with current task only, omits repeated titles and resets graph view on reopen",
  );
  await clickExpression(
    `[...document.querySelectorAll('.task-heading')].find(el=>el.textContent.includes('环境迁移检查'))`,
  );
  await until(
    `!!document.querySelector('.artifact')`,
    "completed task artifacts",
  );
  const downloadPath = path.join(
    app.getPath("temp"),
    `relaya-ui-result-${process.pid}.md`,
  );
  const downloaded = new Promise((resolve, reject) => {
    win.webContents.session.once("will-download", (_event, item) => {
      item.setSavePath(downloadPath);
      item.once("done", (_event, state) =>
        state === "completed" ? resolve() : reject(Error(state)),
      );
    });
  });
  await clickText("下载");
  await Promise.race([
    downloaded,
    pause(10000).then(() => {
      throw Error("Download timed out");
    }),
  ]);
  assert.equal(fs.readFileSync(downloadPath, "utf8"), "Environment verified.");
  fs.unlinkSync(downloadPath);
  passed("completed task artifact downloads with authenticated request");
  await clickExpression(
    `[...document.querySelectorAll('.task-heading')].find(el=>el.textContent.includes('整理测试结果'))`,
  );
  await clickText("接受任务");
  await until(
    `!!document.querySelector('input[aria-label="本机项目目录"]')`,
    "accept transitions to execution",
  );
  await clickLabel("选择项目目录");
  await clickText("执行任务");
  await until(
    `document.querySelector('.task-card.expanded .folio-tab')?.textContent==='执行中'`,
    "start status",
  );
  assert.ok(
    requests.some(
      (req) =>
        req.route === "/api/v1/tasks/RA-044/attempts" &&
        req.body.local_project_path === "/work/RelayA" &&
        req.revision === '"3"',
    ),
  );
  passed("accept and execute use directory and current revision");
  await clickExpression(
    `[...document.querySelectorAll('.task-heading')].find(el=>el.textContent.includes('更新部署文档'))`,
  );
  await clickText("取消任务");
  await clickText("请求取消");
  await until(
    `document.querySelector('.task-card.expanded .folio-tab')?.textContent==='取消中'`,
    "cancellation pending",
  );
  assert.equal(
    fixture.tasks.find((task) => task.task_id === "RA-043").status,
    "running",
  );
  passed("cancel stays pending until execution endpoint confirms");
  const rejected = { ...pendingTask, task_id: "RA-099", title: "待拒绝任务" };
  fixture.tasks.push(rejected);
  publish("task.created");
  await until(
    `document.querySelectorAll('.task-card').length===5`,
    "incoming task",
  );
  await clickExpression(
    `[...document.querySelectorAll('.task-heading')].find(el=>el.textContent.includes('待拒绝任务'))`,
  );
  await clickText("拒绝");
  await clickText("拒绝任务");
  await until(
    `document.querySelector('.task-card.expanded .folio-tab')?.textContent==='已拒绝'`,
    "rejected state",
  );
  assert.equal(rejected.status, "rejected");
  fixture.tasks = fixture.tasks.filter(
    (task) => task.task_id !== rejected.task_id,
  );
  for (let i = 0; i < 5; i++)
    fixture.tasks.push({
      ...pendingTask,
      task_id: `page-${i}`,
      title: `分页任务 ${i}`,
    });
  publish("task.updated");
  await until(
    `document.querySelectorAll('.task-card').length===8`,
    "task pagination",
  );
  await clickLabel("下一页");
  assert.equal(
    await evaluate(`document.querySelectorAll('.task-card').length`),
    1,
  );
  await clickLabel("上一页");
  assert.equal(
    await evaluate(`document.querySelectorAll('.task-card').length`),
    8,
  );
  fixture.tasks = fixture.tasks.filter(
    (task) => !task.task_id.startsWith("page-"),
  );
  publish("task.updated");
  await until(
    `document.querySelectorAll('.task-card').length===4`,
    "pagination reset",
  );
  passed(
    "reject confirmation and pagination remain consistent after SSE updates",
  );
  await clickLabel("账户菜单");
  await clickText("我的协作网络");
  await until(
    `document.querySelector('.network-dialog')?.textContent.includes('我的协作网络')`,
    "personal graph",
  );
  assert.deepEqual(
    await evaluate(
      `[...document.querySelectorAll('.network-depth select')].at(-1).textContent.trim()`,
    ),
    "我的任务展开协作成员",
  );
  assert.equal(
    await evaluate(
      `[...document.querySelectorAll('.network-depth select')].at(-1).value`,
    ),
    "2",
  );
  await clickLabel("显示关联清单");
  await input(".network-depth select", "closed");
  assert.equal(
    await evaluate(`document.querySelectorAll('.network-list-row').length`),
    3,
  );
  await input(".network-depth select", "all");
  await evaluate(
    `document.querySelector('.network-dialog [aria-label="关闭"]').focus()`,
  );
  win.webContents.sendInputEvent({ type: "keyDown", keyCode: "Tab" });
  win.webContents.sendInputEvent({ type: "keyUp", keyCode: "Tab" });
  assert.ok(
    await evaluate(`!!document.activeElement.closest('.network-dialog')`),
  );
  win.webContents.sendInputEvent({ type: "keyDown", keyCode: "Escape" });
  win.webContents.sendInputEvent({ type: "keyUp", keyCode: "Escape" });
  await until(
    `!document.querySelector('.network-dialog')`,
    "keyboard closes personal graph",
  );
  passed("personal network supports keyboard focus containment and Escape");
  await clickText("智能体");
  await until(`document.querySelectorAll('.agent-card').length===2`, "agents");
  await clickText("设为默认");
  await until(
    `document.querySelector('.agent-claude .default-label')?.textContent.includes('默认智能体')`,
    "default persisted",
  );
  assert.equal(fixture.settings.default_agent_id, "a_claude");
  passed("default agent persists through settings API");
  await screenshot("agents-desktop");
  await clickText("组织");
  await until(`document.querySelectorAll('.member-card').length===2`, "team");
  await screenshot("team-desktop");
  await clickLabel("查看 林远 的详情");
  await until(
    `document.querySelectorAll('.device-row').length===1`,
    "member devices",
  );
  await clickLabel("关闭");
  passed("team member details show real devices");
  await openSettings();
  await screenshot("settings-desktop");
  await input(".profile-settings .field input", "王宁的工作台");
  await clickText("任务");
  await until(
    `document.querySelector('.confirm-dialog')?.textContent.includes('离开设置')`,
    "unsaved guard",
  );
  await clickText("返回");
  assert.equal(
    await evaluate(
      `document.querySelector('.profile-settings .field input').value`,
    ),
    "王宁的工作台",
  );
  fixture.settings.revision++;
  publish("settings.updated");
  await pause(500);
  assert.equal(
    await evaluate(
      `document.querySelector('.profile-settings .field input').value`,
    ),
    "王宁的工作台",
  );
  await clickText("保存设置");
  await until(
    `[...document.querySelectorAll('button')].some(el=>el.textContent==='载入最新设置')`,
    "conflict recovery",
  );
  assert.ok(
    !(
      await evaluate(`document.querySelector('.service-status').textContent`)
    ).includes("异常"),
  );
  await clickText("载入最新设置");
  await clickText("放弃更改");
  await until(`!document.querySelector('.confirm-dialog')`, "reload settings");
  await input(".profile-settings .field input", "王宁的工作台");
  await clickText("保存设置");
  await until(
    `document.querySelector('.saved-at')?.textContent.includes('上次保存')`,
    "settings saved",
  );
  assert.equal(fixture.settings.profile.display_name, "王宁的工作台");
  passed("dirty settings survive refresh, conflict and navigation guards");
  await clickText("生成");
  assert.equal(
    await evaluate(`document.querySelector('#network-key').value.length`),
    64,
  );
  await clickLabel("显示网络密钥");
  assert.equal(
    await evaluate(`document.querySelector('#network-key').type`),
    "text",
  );
  await clickText("保存连接");
  await until(
    `document.querySelector('#network-key').value===''`,
    "key cleared after save",
  );
  assert.ok(
    requests.some(
      (req) =>
        req.route === "/api/v1/connection" &&
        req.method === "PATCH" &&
        req.body.keyLength === 64,
    ),
  );
  await clickText("清除密钥");
  await clickText("返回");
  assert.equal(fixture.connection.enabled, true);
  passed("network key generation, visibility, save and discard");
  win.setContentSize(390, 844);
  await pause(400);
  await screenshot("settings-mobile");
  assert.ok(
    await evaluate(`document.documentElement.scrollWidth<=window.innerWidth+1`),
  );
  await clickText("任务");
  await pause(300);
  await screenshot("workbench-mobile");
  assert.ok(
    await evaluate(`document.documentElement.scrollWidth<=window.innerWidth+1`),
  );
  passed("390px settings and task layout do not overflow");
  win.webContents.debugger.attach("1.3");
  await win.webContents.debugger.sendCommand("Emulation.setEmulatedMedia", {
    features: [{ name: "prefers-reduced-motion", value: "reduce" }],
  });
  assert.ok(
    await evaluate(`matchMedia('(prefers-reduced-motion: reduce)').matches`),
  );
  assert.equal(
    await evaluate(
      `getComputedStyle(document.querySelector('.task-card')).animationName`,
    ),
    "none",
  );
  win.webContents.debugger.detach();
  passed("reduced motion disables animated card entrances");
  api.setTaskFailure(true);
  publish("task.updated");
  await until(
    `document.querySelector('.error-state')?.textContent.includes('暂时无法读取任务')`,
    "read failure",
  );
  assert.equal(
    await evaluate(`document.querySelectorAll('.task-card').length`),
    4,
  );
  assert.ok(
    !(
      await evaluate(`document.querySelector('.service-status').textContent`)
    ).includes("异常"),
  );
  passed("task request failure keeps cached tasks and local health");
  assert.deepEqual(errors, []);
  passed("no renderer console errors");
}
run()
  .then(() => {
    fs.writeFileSync(
      path.join(output, "checks.json"),
      JSON.stringify(
        {
          checks,
          consoleErrors: errors,
          requests: requests.filter((req) => req.method !== "GET"),
          viewport: { width: 1440, height: 1024 },
          engine: process.versions,
        },
        null,
        2,
      ),
    );
    console.log(`UI checks passed: ${checks.length}`);
    events.forEach((res) => res.end());
    server.close();
    win.destroy();
    app.exit(0);
  })
  .catch(async (error) => {
    console.error(error.stack);
    if (win) await screenshot("failure").catch(() => {});
    fs.writeFileSync(
      path.join(output, "checks.json"),
      JSON.stringify(
        {
          checks,
          consoleErrors: errors,
          requests: requests.slice(-15),
          failure: String(error),
        },
        null,
        2,
      ),
    );
    events.forEach((res) => res.end());
    server.close();
    win?.destroy();
    app.exit(1);
  });
