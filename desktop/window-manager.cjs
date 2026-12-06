const fsSync = require("node:fs");
const fs = require("node:fs/promises");
const path = require("node:path");
const selectDirectoryChannel = "suxuan:select-directory";
const selectFileChannel = "suxuan:select-file";
const serviceChannels = {
  getState: "suxuan:services:get-state",
  restart: "suxuan:services:restart",
  stateChange: "suxuan:services:state-change",
};

function hasOrigin(value, origin) {
  try { const parsed = new URL(value); return !parsed.username && !parsed.password && parsed.origin === origin; }
  catch { return false; }
}

function pickerOptions(kind, options = {}) {
  if (!options || typeof options !== "object" || Array.isArray(options)) {
    throw new TypeError("invalid desktop picker options");
  }
  const { title, defaultPath, allowCreate } = options;
  if ((title !== undefined && (typeof title !== "string" || title.length > 120))
    || (defaultPath !== undefined && (typeof defaultPath !== "string" || !path.isAbsolute(defaultPath) || defaultPath.includes("\0")))
    || (allowCreate !== undefined && (kind !== "directory" || typeof allowCreate !== "boolean"))) {
    throw new TypeError("invalid desktop picker options");
  }
  const properties = kind === "directory" ? ["openDirectory"] : ["openFile"];
  if (allowCreate) properties.push("createDirectory");
  return { title: title || (kind === "directory" ? "选择目录" : "选择文件"), ...(defaultPath === undefined ? {} : { defaultPath }), properties };
}

function nativeWindowOptions(platform = process.platform) {
  if (platform === "darwin") return {
    backgroundColor: "#00000000", titleBarStyle: "hiddenInset",
    trafficLightPosition: { x: 14, y: 14 }, vibrancy: "under-window", visualEffectState: "active",
  };
  if (platform === "win32") return {
    backgroundColor: "#00000000", backgroundMaterial: "mica", titleBarStyle: "hidden",
    titleBarOverlay: { color: "#00000000", height: 36 },
  };
  return {};
}

function showRunNotification(Notification, window, details, onClick) {
  if (!details || !["completed", "failed"].includes(details.status)
    || typeof details.title !== "string" || !details.title.trim() || details.title.length > 160) {
    throw new TypeError("invalid run notification");
  }
  if (window.isFocused() || !Notification.isSupported()) return false;
  const notification = new Notification({
    title: details.status === "completed" ? "任务已完成" : "任务执行失败",
    body: details.title.trim(),
  });
  notification.once("click", onClick);
  notification.on("failed", (_event, error) => console.error("Suxuan notification failed", error));
  notification.show();
  return true;
}

function createWindowManager({ BrowserWindow, Notification, dialog, iconPath, ipcMain, isQuitting, platform = process.platform, preloadPath, services, shell, userDataDir }) {
  let mainWindow;
  let uiOrigin;

  function validateSender(event) {
    if (!mainWindow || mainWindow.isDestroyed() || event.sender !== mainWindow.webContents
      || event.senderFrame !== mainWindow.webContents.mainFrame
      || !hasOrigin(event.senderFrame?.url, uiOrigin)) {
      throw new Error("invalid desktop IPC sender");
    }
  }
  async function selectPath(event, kind, options) {
    validateSender(event);
    const result = await dialog.showOpenDialog(mainWindow, pickerOptions(kind, options));
    return result.canceled || result.filePaths.length !== 1 ? null : result.filePaths[0];
  }
  function registerIpcHandlers() {
    ipcMain.handle("suxuan:notify", (event, details) => {
      validateSender(event);
      return !isQuitting() && showRunNotification(Notification, mainWindow, details, focus);
    });
    ipcMain.handle("suxuan:open-adapter-directory", async (event, ...args) => {
      validateSender(event);
      if (args.length) throw new Error("adapter directory does not accept arguments");
      if (!path.isAbsolute(userDataDir)) throw new Error("invalid user data directory");
      const directory = path.join(userDataDir, "adapters");
      await fs.mkdir(directory, { recursive: true, mode: 0o700 });
      if (!(await fs.lstat(directory)).isDirectory()) throw new Error("invalid adapter directory");
      const diagnostic = await shell.openPath(directory);
      if (diagnostic) throw new Error(diagnostic);
      return directory;
    });
    ipcMain.handle(selectDirectoryChannel, (event, options) => selectPath(event, "directory", options));
    ipcMain.handle(selectFileChannel, (event, options) => selectPath(event, "file", options));
    ipcMain.handle(serviceChannels.getState, (event) => {
      validateSender(event);
      return services.getState();
    });
    ipcMain.handle(serviceChannels.restart, (event, name) => {
      validateSender(event);
      if (name !== "hub" && name !== "studio") throw new Error("invalid service name");
      return services.restart(name);
    });
    services.onStateChange((state) => {
      if (!mainWindow || mainWindow.isDestroyed()) return;
      const url = mainWindow.webContents.getURL();
      if (hasOrigin(url, uiOrigin)) mainWindow.webContents.send(serviceChannels.stateChange, state);
    });
  }
  async function open({ url }) {
    if (mainWindow && !mainWindow.isDestroyed()) { focus(); return mainWindow; }
    uiOrigin = new URL(url).origin;
    mainWindow = new BrowserWindow({
      width: 1440, height: 960, minWidth: 1100, minHeight: 700, show: false,
      ...(iconPath && fsSync.existsSync(iconPath) ? { icon: iconPath } : {}),
      ...nativeWindowOptions(platform),
      webPreferences: { contextIsolation: true, nodeIntegration: false, sandbox: true, preload: preloadPath },
    });
    mainWindow.webContents.setWindowOpenHandler(() => ({ action: "deny" }));
    const guardNavigation = (event, target) => {
      if (!hasOrigin(target, uiOrigin)) event.preventDefault();
    };
    mainWindow.webContents.on("will-navigate", guardNavigation);
    mainWindow.webContents.on("will-redirect", guardNavigation);
    mainWindow.on("close", (event) => {
      if (isQuitting()) return;
      event.preventDefault();
      mainWindow.hide();
    });
    mainWindow.once("ready-to-show", () => { if (!mainWindow.isDestroyed()) mainWindow.show(); });
    await mainWindow.loadURL(url);
    return mainWindow;
  }
  function focus() {
    if (isQuitting() || !mainWindow || mainWindow.isDestroyed()) return;
    if (mainWindow.isMinimized()) mainWindow.restore();
    mainWindow.show();
    mainWindow.focus();
  }
  return { focus, getWindow: () => mainWindow && !mainWindow.isDestroyed() ? mainWindow : undefined, open, registerIpcHandlers };
}

module.exports = { createWindowManager, nativeWindowOptions, showRunNotification };
