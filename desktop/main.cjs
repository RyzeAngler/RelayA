const { app, BrowserWindow, dialog } = require("electron");
const { spawn } = require("node:child_process");
const fs = require("node:fs");
const http = require("node:http");
const net = require("node:net");
const path = require("node:path");

app.setName("RelayA");

const hasSingleInstance = app.requestSingleInstanceLock();
if (!hasSingleInstance) {
  app.quit();
} else {
  let hubProcess;
  let hubPort;
  let mainWindow;
  let quitting = false;

  function resourcePath(...parts) {
    const root = app.isPackaged ? process.resourcesPath : path.join(__dirname, "resources");
    return path.join(root, ...parts);
  }

  function hubBinary() {
    const name = process.platform === "win32" ? "relay-hub.exe" : "relay-hub";
    return resourcePath("relay-hub", name);
  }

  function findFreePort() {
    return new Promise((resolve, reject) => {
      const server = net.createServer();
      server.once("error", reject);
      server.listen(0, "127.0.0.1", () => {
        const address = server.address();
        const port = typeof address === "object" && address ? address.port : 0;
        server.close((error) => (error ? reject(error) : resolve(port)));
      });
    });
  }

  function waitForHealth(port, child) {
    return new Promise((resolve, reject) => {
      const deadline = Date.now() + 15000;
      let timer;
      const check = () => {
        if (Date.now() > deadline) {
          reject(new Error("RelayA 服务启动超时"));
          return;
        }
        const request = http.get(`http://127.0.0.1:${port}/api/v1/health`, (response) => {
          response.resume();
          if (response.statusCode === 200) {
            clearTimeout(timer);
            resolve();
            return;
          }
          timer = setTimeout(check, 150);
        });
        request.on("error", () => {
          timer = setTimeout(check, 150);
        });
        request.setTimeout(1000, () => request.destroy());
      };
      child.once("exit", (_code, signal) => {
        if (!quitting) {
          clearTimeout(timer);
          reject(new Error(`RelayA 服务提前退出（${signal || "未知错误"}）`));
        }
      });
      check();
    });
  }

  async function startHub() {
    if (hubProcess && !hubProcess.killed && hubPort) return hubPort;

    const binary = hubBinary();
    if (!fs.existsSync(binary)) {
      throw new Error(`找不到 RelayA 服务文件：${binary}`);
    }

    const dataRoot = path.join(app.getPath("userData"), "data");
    const dataDir = path.join(dataRoot, "runtime");
    const fileDir = path.join(dataRoot, "files");
    const dbPath = path.join(dataRoot, "relaya.db");
    const ipcPath = path.join(dataRoot, "relaya.sock");
    const staticDir = resourcePath("frontend");
    fs.mkdirSync(dataRoot, { recursive: true });
    fs.mkdirSync(dataDir, { recursive: true });
    fs.mkdirSync(fileDir, { recursive: true });

    const port = await findFreePort();
    const args = [
      "-db", dbPath,
      "-ipc", ipcPath,
      "-data-dir", dataDir,
      "-file-dir", fileDir,
      "-static-dir", staticDir,
      "-http", `127.0.0.1:${port}`,
      "-name", "RelayA",
      "-api-token", "",
    ];
    hubProcess = spawn(binary, args, {
      cwd: dataRoot,
      windowsHide: true,
      stdio: ["ignore", "pipe", "pipe"],
    });
    hubProcess.stdout.on("data", (chunk) => console.log(`[relay-hub] ${chunk}`));
    hubProcess.stderr.on("data", (chunk) => console.error(`[relay-hub] ${chunk}`));
    await waitForHealth(port, hubProcess);
    hubPort = port;
    return port;
  }

  function stopHub() {
    if (!hubProcess || hubProcess.killed) return;
    hubProcess.kill();
    hubProcess = undefined;
    hubPort = undefined;
  }

  async function createWindow() {
    const port = await startHub();
    mainWindow = new BrowserWindow({
      width: 1440,
      height: 960,
      minWidth: 1100,
      minHeight: 700,
      show: false,
      webPreferences: {
        contextIsolation: true,
        nodeIntegration: false,
        sandbox: true,
        preload: path.join(__dirname, "preload.cjs"),
      },
    });
    mainWindow.webContents.setWindowOpenHandler(() => ({ action: "deny" }));
    await mainWindow.loadURL(`http://127.0.0.1:${port}/`);
    mainWindow.once("ready-to-show", () => mainWindow.show());
  }

  app.on("second-instance", () => {
    if (mainWindow) {
      if (mainWindow.isMinimized()) mainWindow.restore();
      mainWindow.focus();
    }
  });

  app.whenReady().then(async () => {
    try {
      await createWindow();
    } catch (error) {
      console.error(error);
      await dialog.showMessageBox({
        type: "error",
        title: "RelayA 启动失败",
        message: error instanceof Error ? error.message : String(error),
        detail: "请重启 RelayA；如果问题持续，请检查本机安全软件是否拦截了应用。",
      });
      app.quit();
    }
  });

  app.on("before-quit", () => {
    quitting = true;
    stopHub();
  });
  app.on("window-all-closed", () => {
    if (process.platform !== "darwin") app.quit();
  });
  app.on("activate", () => {
    if (BrowserWindow.getAllWindows().length === 0) createWindow().catch(console.error);
  });
}
