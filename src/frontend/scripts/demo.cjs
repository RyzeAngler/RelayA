const {
  app,
  BrowserWindow,
  Menu,
  dialog,
  ipcMain,
  Notification,
} = require("electron");
const {
  nativeWindowOptions,
  showRunNotification,
} = require("../../../desktop/window-manager.cjs");
const { randomBytes } = require("node:crypto");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const { createDemoData } = require("./demo-data.cjs");
const { createFixtureServer } = require("./fixture-server.cjs");

app.setName("Suxuan Demo");
const sessionDirectory = fs.mkdtempSync(path.join(os.tmpdir(), "suxuan-demo-"));
app.setPath("userData", sessionDirectory);
const fixture = createDemoData();
const hubToken = randomBytes(24).toString("hex");
const studioToken = randomBytes(24).toString("hex");
const api = createFixtureServer({
  fixture,
  token: hubToken,
  studioToken,
  simulate: true,
});
let window;
let nextTask = 21;
let resetting = false;

async function start() {
  await app.whenReady();
  await new Promise((resolve, reject) => {
    api.server.once("error", reject);
    api.server.listen(0, "127.0.0.1", resolve);
  });
  const origin = `http://127.0.0.1:${api.server.address().port}`;
  let servicesState = {
    hub: {
      status: "ready",
      baseUrl: origin,
      apiToken: hubToken,
      diagnostics: "",
    },
    studio: {
      status: "ready",
      baseUrl: origin,
      apiToken: studioToken,
      diagnostics: "",
    },
  };
  function validateSender(event) {
    if (
      event.sender !== window?.webContents ||
      event.senderFrame !== window.webContents.mainFrame ||
      new URL(event.senderFrame.url).origin !== origin
    )
      throw new Error("invalid desktop IPC sender");
  }
  async function pickPath(event, kind, options = {}) {
    validateSender(event);
    const properties = [kind === "directory" ? "openDirectory" : "openFile"];
    if (kind === "directory" && options.allowCreate === true)
      properties.push("createDirectory");
    const result = await dialog.showOpenDialog(window, {
      title: options.title,
      defaultPath: options.defaultPath,
      properties,
    });
    return !result.canceled && result.filePaths.length === 1
      ? result.filePaths[0]
      : null;
  }
  ipcMain.handle("suxuan:select-directory", (event, options) =>
    pickPath(event, "directory", options),
  );
  ipcMain.handle("suxuan:select-file", (event, options) =>
    pickPath(event, "file", options),
  );
  ipcMain.handle("suxuan:notify", (event, details) => {
    validateSender(event);
    return showRunNotification(Notification, window, details, () => {
      if (window.isDestroyed()) return;
      if (window.isMinimized()) window.restore();
      window.show();
      window.focus();
    });
  });
  ipcMain.handle("suxuan:open-adapter-directory", (event) => {
    validateSender(event);
    return path.join(sessionDirectory, "adapters");
  });
  ipcMain.handle("suxuan:services:get-state", (event) => {
    validateSender(event);
    return servicesState;
  });
  ipcMain.handle("suxuan:services:restart", (event, name) => {
    validateSender(event);
    if (name !== "hub" && name !== "studio")
      throw new Error("invalid service name");
    servicesState = {
      ...servicesState,
      [name]: {
        status: "ready",
        baseUrl: origin,
        apiToken: name === "hub" ? hubToken : studioToken,
        diagnostics: "",
      },
    };
    window.webContents.send("suxuan:services:state-change", servicesState);
    return servicesState;
  });
  window = new BrowserWindow({
    width: 1440,
    height: 1000,
    minWidth: 390,
    minHeight: 600,
    title: "Suxuan · 交互演示（模拟数据）",
    ...nativeWindowOptions(),
    show: false,
    webPreferences: {
      preload: path.resolve(__dirname, "../../../desktop/preload.cjs"),
      contextIsolation: true,
      sandbox: true,
      partition: "suxuan-demo",
    },
  });
  window.on("page-title-updated", (event) => event.preventDefault());
  window.webContents.on("will-prevent-unload", (event) => {
    if (resetting) {
      event.preventDefault();
      return;
    }
    const answer = dialog.showMessageBoxSync(window, {
      type: "question",
      message: "退出演示？",
      detail: "还有未保存的更改。",
      buttons: ["继续编辑", "放弃并退出"],
      defaultId: 0,
      cancelId: 0,
    });
    if (answer === 1) event.preventDefault();
  });
  window.webContents.setWindowOpenHandler(() => ({ action: "deny" }));
  window.webContents.on("console-message", (event) => {
    if (event.level === "error") console.error(event.message);
  });
  Menu.setApplicationMenu(
    Menu.buildFromTemplate([
      {
        label: "Suxuan Demo",
        submenu: [{ role: "about" }, { type: "separator" }, { role: "quit" }],
      },
      {
        label: "演示",
        submenu: [
          {
            label: "重置全部演示数据",
            accelerator: "CmdOrCtrl+Shift+R",
            click: () => {
              resetting = true;
              api.reset(createDemoData());
              nextTask = 21;
              Menu.getApplicationMenu().getMenuItemById(
                "task-failure",
              ).checked = false;
              window.webContents.once("did-finish-load", () => {
                resetting = false;
              });
              window.webContents.reloadIgnoringCache();
            },
          },
          {
            label: "模拟收到新任务",
            accelerator: "CmdOrCtrl+Shift+N",
            click: () => {
              const task = structuredClone(createDemoData().tasks[1]);
              task.task_id = `DEMO-${String(nextTask++).padStart(3, "0")}`;
              task.title = `新增接口检查 ${nextTask - 1}`;
              task.payload.title = task.title;
              task.created_at =
                task.received_at =
                task.updated_at =
                  new Date().toISOString();
              task.recipient = structuredClone(fixture.node.person);
              fixture.tasks.unshift(task);
              api.publish("task.created");
            },
          },
          {
            id: "task-failure",
            label: "模拟任务读取失败",
            type: "checkbox",
            click: (item) => api.setTaskFailure(item.checked),
          },
          { type: "separator" },
          { role: "reload", label: "刷新页面（保留模拟状态）" },
          { role: "toggleDevTools", label: "开发者工具" },
        ],
      },
      {
        label: "编辑",
        submenu: [
          { role: "undo" },
          { role: "redo" },
          { type: "separator" },
          { role: "cut" },
          { role: "copy" },
          { role: "paste" },
          { role: "selectAll" },
        ],
      },
      {
        label: "视图",
        submenu: [
          { role: "resetZoom" },
          { role: "zoomIn" },
          { role: "zoomOut" },
          { role: "togglefullscreen" },
        ],
      },
      { role: "windowMenu" },
    ]),
  );
  const url = `http://127.0.0.1:${api.server.address().port}`;
  await window.loadURL(url);
  window.show();
  window.focus();
  console.log(
    `Suxuan 演示已启动：${fixture.tasks.length} 个任务，${fixture.members.length} 位成员。`,
  );
  console.log(
    "使用顶部系统菜单「演示」重置数据、增加任务或模拟读取失败。关闭窗口退出。",
  );
}

app.on("window-all-closed", () => app.quit());
app.on("will-quit", () => {
  void api.close();
  try {
    fs.rmSync(sessionDirectory, { recursive: true, force: true });
  } catch {
    /* Chromium may still be releasing its temporary cache on Windows. */
  }
});
start().catch((error) => {
  console.error(error);
  app.exit(1);
});
