const { app, BrowserWindow, ipcMain } = require("electron");
const { nativeWindowOptions } = require("../../../desktop/window-manager.cjs");
const { createFixtureServer } = require("./fixture-server.cjs");
const fs = require("node:fs");
const path = require("node:path");
const os = require("node:os");
const assert = require("node:assert/strict");
const fixture = structuredClone(require("./fixtures.json"));
const pendingTask = structuredClone(
  fixture.tasks.find((task) => task.status === "pending_acceptance"),
);
const output = process.env.SUXUAN_UI_EVIDENCE_DIR
  ? path.resolve(__dirname, process.env.SUXUAN_UI_EVIDENCE_DIR)
  : fs.mkdtempSync(path.join(os.tmpdir(), "suxuan-ui-evidence-"));
console.log("UI evidence:", output);
const checks = [];
const errors = [];
const captures = [];
const profile = fs.mkdtempSync(path.join(os.tmpdir(), "suxuan-verify-ui-"));
app.setPath("userData", profile);
app.on("window-all-closed", () => {});
let win;
let servicesState;
fs.mkdirSync(output, { recursive: true });
app.commandLine.appendSwitch("force-device-scale-factor", "1");
app.disableHardwareAcceleration();
// Vite replaces hashed chunks on each build. Keep the test window on one
// complete build while other workspace checks are running.
const dist = path.join(profile, "fixture-ui");
fs.cpSync(path.resolve(__dirname, "../dist"), dist, { recursive: true });
app.once("will-quit", () => fs.rmSync(dist, { recursive: true, force: true }));
const api = createFixtureServer({
  dist,
  fixture,
  token: "ui-hub-token",
  studioToken: "ui-studio-token",
});
const { server, requests, publish } = api;
const pause = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const evaluate = async (code) => {
  try {
    return await win.webContents.executeJavaScript(code, true);
  } catch (error) {
    throw new Error(`Renderer evaluation failed: ${code}`, { cause: error });
  }
};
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
    `(() => {const el=document.querySelector(${JSON.stringify(selector)});const proto=el.tagName==='SELECT'?HTMLSelectElement.prototype:el.tagName==='TEXTAREA'?HTMLTextAreaElement.prototype:HTMLInputElement.prototype;Object.getOwnPropertyDescriptor(proto,'value').set.call(el,${JSON.stringify(value)});el.dispatchEvent(new Event(el.tagName==='SELECT'?'change':'input',{bubbles:true}));})()`,
  );
  await pause(120);
}
async function screenshot(name, bounds) {
  win.webContents.sendInputEvent({ type: "mouseMove", x: 5, y: 5 });
  await until(
    `!document.querySelector('[data-sonner-toast]')`,
    "transient notifications cleared",
  );
  await pause(400);
  await evaluate(
    "window.scrollTo(0,0);document.getElementById('main-content')?.scrollTo(0,0)",
  );
  await pause(200);
  const capture = await win.webContents.capturePage(bounds);
  assert.ok(!capture.isEmpty(), `empty Electron capture: ${name}`);
  fs.writeFileSync(path.join(output, `${name}.png`), capture.toPNG());
  captures.push({ name, ...capture.getSize() });
}
async function captureThemes(name) {
  const previous = await evaluate("document.documentElement.dataset.theme");
  for (const theme of ["light", "dark", previous]) {
    if ((await evaluate("document.documentElement.dataset.theme")) !== theme) {
      await clickLabel(theme === "dark" ? "切换深色主题" : "切换浅色主题");
      await until(
        `document.documentElement.dataset.theme === '${theme}'`,
        `${theme} theme`,
      );
    }
    assert.equal(
      await evaluate("getComputedStyle(document.documentElement).colorScheme"),
      theme,
    );
    assert.ok(
      await evaluate(
        `[document.documentElement, document.body, document.querySelector('#root')].every(el=>getComputedStyle(el).backgroundColor==='rgba(0, 0, 0, 0)')`,
      ),
    );
    if (
      theme !== previous ||
      !captures.some((c) => c.name === `${name}-${theme}`)
    )
      await screenshot(`${name}-${theme}`);
  }
}
function passed(name) {
  checks.push(name);
  console.log(`PASS ${name}`);
}
async function openSettings() {
  await clickLabel("设置");
  await until(
    `!!document.querySelector(".storage-settings")`,
    "storage settings",
  );
}
async function run() {
  await app.whenReady();
  app.dock?.hide();
  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  let openedAdapterDirCount = 0;
  const notifications = [];
  ipcMain.handle("suxuan:notify", (event, details) => {
    assert.equal(event.senderFrame, win.webContents.mainFrame);
    notifications.push(details);
    return true;
  });
  ipcMain.handle("suxuan:select-directory", (event, { title } = {}) => {
    assert.equal(event.sender, win.webContents);
    if (title === "选择项目目录") return "/work/PlainProject";
    if (title === "选择数据目录") return "/work/SuxuanData";
    if (title === "选择文件目录") return "/work/SuxuanFiles";
    return "/work/Suxuan";
  });
  ipcMain.handle("suxuan:select-file", (event) => {
    assert.equal(event.sender, win.webContents);
    return "/fixture/bin/configured-codex";
  });
  ipcMain.handle("suxuan:open-adapter-directory", (event) => {
    assert.equal(event.sender, win.webContents);
    openedAdapterDirCount += 1;
    return "/work/Suxuan/adapters";
  });
  const origin = `http://127.0.0.1:${server.address().port}`;
  const readyHub = {
    status: "ready",
    baseUrl: origin,
    apiToken: "ui-hub-token",
    diagnostics: "",
  };
  const readyStudio = {
    status: "ready",
    baseUrl: origin,
    apiToken: "ui-studio-token",
    diagnostics: "",
  };
  servicesState = { hub: { ...readyHub }, studio: { ...readyStudio } };
  ipcMain.handle("suxuan:services:get-state", (event) => {
    assert.equal(event.sender, win.webContents);
    return servicesState;
  });
  ipcMain.handle("suxuan:services:restart", (event, name) => {
    assert.equal(event.sender, win.webContents);
    assert.ok(["hub", "studio"].includes(name));
    servicesState = {
      ...servicesState,
      [name]: name === "hub" ? { ...readyHub } : { ...readyStudio },
    };
    win.webContents.send("suxuan:services:state-change", servicesState);
    return servicesState;
  });
  win = new BrowserWindow({
    ...nativeWindowOptions(),
    width: 1440,
    height: 1024,
    useContentSize: true,
    show: false,
    webPreferences: {
      preload: path.resolve(__dirname, "../../../desktop/preload.cjs"),
      contextIsolation: true,
      sandbox: true,
      backgroundThrottling: false,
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
    `document.querySelectorAll('.hub-task-row').length===4`,
    "four real API task cards",
  );
  assert.deepEqual(
    await evaluate(`[
    document.querySelector(".top-frame").getBoundingClientRect().height,
    document.querySelector(".workspace-rail").getBoundingClientRect().width
  ]`),
    [36, 48],
  );
  assert.ok(
    await evaluate(
      `!document.querySelector("#workspace-sidebar,[aria-label=用量]") && !!document.querySelector(".workspace-rail [aria-current=page][aria-label=任务]")`,
    ),
  );
  passed("Hub rail, workspace switch and 36px/48px L-shaped shell");
  assert.equal(
    await evaluate(
      "document.querySelector('.hub-list').getBoundingClientRect().width",
    ),
    350,
  );
  assert.deepEqual(
    await evaluate(
      "[...document.querySelectorAll('.hub-filter-row .chip-btn')].map(el=>el.textContent)",
    ),
    ["全部", "待处理", "执行中", "已完成"],
  );
  await captureThemes("tasks");
  await clickLabel("搜索和排序任务");
  await input('[aria-label="搜索任务"]', "部署");
  assert.equal(
    await evaluate(`document.querySelectorAll('.hub-task-row').length`),
    1,
  );
  await input('[aria-label="搜索任务"]', "不存在的任务");
  assert.ok(await evaluate(`!!document.querySelector('.empty-state')`));
  await input('[aria-label="搜索任务"]', "");
  await input('[aria-label="任务范围"]', "sent");
  assert.equal(
    await evaluate(`document.querySelectorAll('.hub-task-row').length`),
    2,
  );
  await input('[aria-label="任务范围"]', "all");
  await clickExpression(
    `[...document.querySelectorAll('.hub-filter-row .chip-btn')].find(el=>el.textContent==='待处理')`,
  );
  assert.equal(
    await evaluate(`document.querySelectorAll('.hub-task-row').length`),
    2,
  );
  await clickText("全部");
  await clickLabel("任务排序");
  await clickText("最近更新");
  await clickLabel("任务排序");
  await clickText("创建时间");
  await clickLabel("搜索和排序任务");
  passed("task search, empty results, mailbox and lifecycle filters");
  await clickExpression(
    `[...document.querySelectorAll('.hub-task-row')].find(el=>el.textContent.includes('发布版本审查'))`,
  );
  await until(
    `!!document.querySelector('select[aria-label="已打开项目"]')`,
    "execution controls",
  );
  assert.equal(
    await evaluate(
      `document.querySelector(".hub-detail-heading h2").textContent`,
    ),
    "发布版本审查",
    "detail title survives loading payload.title from the Hub response",
  );
  await input('[aria-label="已打开项目"]', "@pick-directory");
  await click('[data-agent-id="a_claude"]');
  await clickExpression(
    `[...document.querySelectorAll('.hub-task-row')].find(el=>el.textContent.includes('更新部署文档'))`,
  );
  await clickExpression(
    `[...document.querySelectorAll('.hub-task-row')].find(el=>el.textContent.includes('发布版本审查'))`,
  );
  await until(
    `document.querySelector('select[aria-label="已打开项目"]')?.value==='/work/Suxuan'&&document.querySelector('[data-agent-id="a_claude"]')?.getAttribute('aria-pressed')==='true'`,
    "per-task draft restoration",
  );
  passed("task draft survives task switching");
  await evaluate(
    `document.querySelector('.hub-detail .btn-primary').scrollIntoView({block:'center',behavior:'instant'})`,
  );
  const primary = await evaluate(`(() => {
    const button=document.querySelector('.hub-detail .btn-primary');
    return {visible:button.getBoundingClientRect().height>0, enabled:!button.disabled, pill:document.querySelector(".accept-agent-pill.picked")?.dataset.agentId};
  })()`);
  assert.deepEqual(primary, { visible: true, enabled: true, pill: "a_claude" });
  passed(
    "accept action and selected agent pill reflect the local execution draft",
  );
  await screenshot("workbench-desktop");
  await clickLabel("查看协作关系");
  await until(
    `document.querySelectorAll('.react-flow__node').length>3`,
    "current task and real related tasks",
  );
  assert.ok(
    await evaluate(
      "!document.querySelector('.network-toolbar,.network-footer') && !!document.querySelector('.graph-node.center')",
    ),
  );
  await clickLabel("图谱操作");
  assert.equal(
    await evaluate(`document.querySelector('.network-depth select').value`),
    "2",
  );
  assert.ok(
    await evaluate(
      `!document.querySelector('.network-toolbar strong,.network-footer strong') && !!document.querySelector('.graph-node.center strong')`,
    ),
    "current task name appears only in its node",
  );
  await input(".network-depth select", "2");
  await until(
    `document.querySelectorAll('.react-flow__node').length>3`,
    "related tasks explicitly expanded",
  );
  await until(
    `(() => { const canvas=document.querySelector('.hub-graph-canvas').getBoundingClientRect(); return [...document.querySelectorAll('.react-flow__node')].every(node=>{const r=node.getBoundingClientRect();return r.left>=canvas.left && r.right<=canvas.right && r.top>=canvas.top && r.bottom<=canvas.bottom;}); })()`,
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
  assert.ok(
    await evaluate(
      `[...document.querySelectorAll('.react-flow__edge-path')].every(el=>el.getAttribute('d')?.includes('L'))`,
    ),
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
    await evaluate(
      `document.querySelector('${taskNode} strong').textContent.replace('RA-043 ', '')`,
    ),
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
  passed(
    "real directed edges, task hover, selection, scope and backdrop focus",
  );
  await click('.react-flow__node[data-id="task:RA-043"]');
  await clickText("以此为中心");
  await until(
    `!!document.querySelector('.react-flow__node[data-id="task:RA-043"] [data-center=true]')`,
    "new network center",
  );
  assert.equal(
    await evaluate(`document.querySelector('.network-depth select').value`),
    "2",
  );
  assert.ok(
    await evaluate(`document.querySelectorAll('.react-flow__node').length>3`),
  );
  assert.ok(
    await evaluate(
      `document.querySelector('[aria-label="返回上一个中心"]')?.disabled === false`,
    ),
  );
  await clickLabel("返回上一个中心");
  await until(
    `!!document.querySelector('.react-flow__node[data-id="task:RA-042"] [data-center=true]') && !document.querySelector('[aria-label="返回上一个中心"]') && document.querySelectorAll('.react-flow__node').length>3`,
    "last history entry returns and hides control",
  );
  passed(
    "network back control appears only for actual center history and hides when exhausted",
  );
  await clickLabel("图谱操作");
  win.webContents.sendInputEvent({ type: "mouseMove", x: 5, y: 5 });
  await captureThemes("network");
  await clickLabel("图谱操作");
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
  await clickLabel("任务");
  await until(
    `!document.querySelector('.graph-stage') && !!document.querySelector('.hub-detail')`,
    "task tab restores the expanded task",
  );
  passed("relationship graph list returns to the expanded task");
  await clickLabel("查看协作关系");
  await until(
    `document.querySelectorAll('.react-flow__node').length>3 && !document.querySelector('.network-toolbar,.network-list,.network-footer')`,
    "task graph reopens with default layout",
  );
  await evaluate(
    `document.querySelector('.react-flow__node[data-id="task:RA-042"]').dispatchEvent(new MouseEvent('dblclick',{bubbles:true}))`,
  );
  await until(
    `document.querySelector('.hub-detail-heading h2')?.textContent==='发布版本审查'`,
    "double-click opens the corresponding task",
  );
  await clickLabel("任务");
  await until(`!document.querySelector('.graph-stage')`, "task tab");
  passed(
    "task graph shows real related tasks, double-click opens the task and secondary controls are collapsed by default",
  );
  await clickExpression(
    `[...document.querySelectorAll('.hub-task-row')].find(el=>el.textContent.includes('环境迁移检查'))`,
  );
  await until(
    `!!document.querySelector('.artifact')`,
    "completed task artifacts",
  );
  const downloadPath = path.join(
    app.getPath("temp"),
    `suxuan-ui-result-${process.pid}.md`,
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
    `[...document.querySelectorAll('.hub-task-row')].find(el=>el.textContent.includes('整理测试结果'))`,
  );
  await until(
    `document.querySelector('select[aria-label="已打开项目"]')?.value === ""`,
    "pending task starts without a directory",
  );
  await input('[aria-label="已打开项目"]', "@pick-directory");
  await clickText("接受并独立执行");
  await until(
    `document.querySelector('.hub-execution .badge')?.textContent==='执行中'`,
    "start status",
  );
  assert.ok(
    requests.some(
      (req) =>
        req.route === "/api/v1/tasks/RA-044/accept-and-execute" &&
        req.body.local_project_path === "/work/Suxuan" &&
        req.revision === `"${pendingTask.revision}"`,
    ),
  );
  assert.ok(
    !requests.some(
      (req) => req.route === "/api/v1/tasks/RA-044" && req.method === "PATCH",
    ),
  );
  passed(
    "one request accepts and executes with the chosen directory and current revision",
  );
  await clickExpression(
    `[...document.querySelectorAll('.hub-task-row')].find(el=>el.textContent.includes('更新部署文档'))`,
  );
  await clickText("取消任务");
  await clickText("请求取消");
  await until(
    `document.querySelector('.hub-execution .badge')?.textContent==='取消中'`,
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
    `document.querySelectorAll('.hub-task-row').length===5`,
    "incoming task",
  );
  await clickExpression(
    `[...document.querySelectorAll('.hub-task-row')].find(el=>el.textContent.includes('待拒绝任务'))`,
  );
  await clickText("拒绝任务");
  await clickExpression(
    `[...document.querySelectorAll('[role="alertdialog"] button,[role="dialog"] button')].find(el=>el.textContent.trim()==="拒绝任务")`,
  );
  await until(
    `document.querySelector('.hub-execution .badge')?.textContent==='已拒绝'`,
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
    `document.querySelectorAll('.hub-task-row').length===8`,
    "task pagination",
  );
  await clickLabel("下一页");
  assert.equal(
    await evaluate(`document.querySelectorAll('.hub-task-row').length`),
    1,
  );
  await clickLabel("上一页");
  assert.equal(
    await evaluate(`document.querySelectorAll('.hub-task-row').length`),
    8,
  );
  fixture.tasks = fixture.tasks.filter(
    (task) => !task.task_id.startsWith("page-"),
  );
  publish("task.updated");
  await until(
    `document.querySelectorAll('.hub-task-row').length===4`,
    "pagination reset",
  );
  passed(
    "reject confirmation and pagination remain consistent after SSE updates",
  );
  await clickLabel("协作图谱");
  await until(
    `document.querySelector('.graph-stage .graph-node.center')?.textContent.includes('MEMBER')`,
    "personal graph",
  );
  await clickLabel("图谱操作");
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
  passed("personal graph filters tasks in the list view");
  await clickLabel("组织");
  await until(`document.querySelectorAll('.hub-member').length===2`, "team");
  await captureThemes("team");
  await clickLabel("查看 林远 的详情");
  await until(
    `document.querySelectorAll('.device-row').length===1`,
    "member devices",
  );
  await clickLabel("关闭");
  passed("team member details show real devices");
  await openSettings();
  await captureThemes("settings");
  await clickLabel("选择数据目录");
  await clickLabel("选择文件目录");
  await until(
    `document.querySelector('#setDataDir')?.textContent === '/work/SuxuanData' && document.querySelector('#setFileDir')?.textContent === '/work/SuxuanFiles'`,
    "settings picker values",
  );
  await clickText("保存目录配置");
  await until(
    `!document.querySelector('#setDataDir').disabled`,
    "storage save settled",
  );
  assert.equal(fixture.settings.storage.data_directory, "/work/SuxuanData");
  assert.equal(fixture.settings.storage.file_directory, "/work/SuxuanFiles");
  passed("real directory picker selections saved through settings endpoint");
  await clickText("个人资料");
  await input("#setDisplayName", "王宁的工作台");
  await clickLabel("任务");
  await until(
    `document.querySelector('.confirm-dialog')?.textContent.includes('离开设置')`,
    "unsaved guard",
  );
  await clickText("返回");
  fixture.settings.revision++;
  publish("settings.updated");
  await pause(500);
  assert.equal(
    await evaluate(`document.querySelector('#setDisplayName').value`),
    "王宁的工作台",
  );
  await clickText("保存资料");
  await clickText("载入最新设置");
  await clickText("放弃更改");
  await until(
    `!document.querySelector('.confirm-dialog')`,
    "settings conflict resolved",
  );
  await input("#setDisplayName", "王宁的工作台");
  await clickText("保存资料");
  await until(
    `!document.querySelector('#setDisplayName').disabled`,
    "profile saved",
  );
  assert.equal(fixture.settings.profile.display_name, "王宁的工作台");
  passed("dirty settings survive refresh, conflict and navigation guards");
  await clickText("跨机连接与密钥");
  await clickText("重新生成");
  assert.equal(
    await evaluate(`document.querySelector('#setPairKey').value.length`),
    64,
  );
  await clickText("保存密钥");
  await until(
    `document.querySelector('#setPairKey').value===''`,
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
  passed("network key generation and write-only persistence");
  win.setContentSize(390, 844);
  await pause(400);
  await screenshot("settings-mobile");
  assert.ok(
    await evaluate(`document.documentElement.scrollWidth<=window.innerWidth+1`),
  );
  await clickLabel("任务");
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
      `getComputedStyle(document.querySelector('.hub-task-row')).animationName`,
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
    await evaluate(`document.querySelectorAll('.hub-task-row').length`),
    4,
  );
  assert.ok(
    !(await evaluate(`Boolean(document.querySelector(".service-banner"))`)),
  );
  passed("task request failure keeps cached tasks and local health");
  api.setTaskFailure(false);
  const { runStudioChecks } = require("./studio-ui-checks.cjs");
  await runStudioChecks({
    notifications,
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
    getOpenedAdapterDirCount() {
      return openedAdapterDirCount;
    },
    setHubFailed() {
      servicesState = {
        ...servicesState,
        hub: {
          status: "failed",
          baseUrl: "",
          apiToken: "",
          diagnostics: "Fixture Hub unavailable",
        },
      };
      win.webContents.send("suxuan:services:state-change", servicesState);
    },
  });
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
          captures,
          requests: requests.filter((req) => req.method !== "GET"),
          viewport: { width: 1440, height: 1024 },
          engine: process.versions,
        },
        null,
        2,
      ),
    );
    console.log(`UI checks passed: ${checks.length}`);
    win.destroy();
    return api.close().then(() => setImmediate(() => app.exit(0)));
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
    win?.destroy();
    await api.close();
    setImmediate(() => app.exit(1));
  });
