const { app, BrowserWindow, dialog, ipcMain, Menu, MenuItem } = require("electron");
const { spawn } = require("node:child_process");
const { randomBytes } = require("node:crypto");
const fs = require("node:fs");
const http = require("node:http");
const net = require("node:net");
const path = require("node:path");
const { buildProviderEnvironment } = require("./provider-environment.cjs");
const { createCodexRunner, installCodexPlugin, resolveCodexExecutable } = require("./codex-plugin.cjs");

app.setName("RelayA");

const hasSingleInstance = app.requestSingleInstanceLock();
if (!hasSingleInstance) {
  app.quit();
} else {
  let hubProcess;
  let hubPort;
  let hubIpcPath;
  let mainWindow;
  let quitting = false;
	let installingCodexPlugin = false;
	let apiToken;
	let stopHubPromise;
	const selectProjectDirectoryChannel = "relaya:select-project-directory";

  function resourcePath(...parts) {
    const root = app.isPackaged ? process.resourcesPath : path.join(__dirname, "resources");
    return path.join(root, ...parts);
  }

  function hubBinary() {
    const name = process.platform === "win32" ? "relay-hub.exe" : "relay-hub";
    return resourcePath("relay-hub", name);
  }

  async function installIntoCodex() {
    if (installingCodexPlugin) return;
    installingCodexPlugin = true;
    let executable;
    let codexHome;
    try {
      const environment = buildProviderEnvironment();
      // An explicit Desktop launch profile takes precedence over shell startup files.
      for (const key of ["CODEX_HOME", "RELAYA_CODEX_PATH"]) {
        if (process.env[key]) environment[key] = process.env[key];
      }
      if (environment.CODEX_HOME && !path.isAbsolute(environment.CODEX_HOME)) {
        throw new Error("CODEX_HOME 必须是绝对路径。请在启动 RelayA 时指定目标 Codex 配置目录的完整路径。");
      }
      codexHome = environment.CODEX_HOME || path.join(app.getPath("home"), ".codex");
      executable = resolveCodexExecutable(environment);
      const marketplaceRoot = resourcePath("codex-plugin");
      if (!fs.existsSync(path.join(marketplaceRoot, ".agents", "plugins", "marketplace.json"))) {
        throw new Error("找不到已构建的 RelayA Codex 插件。源码开发请先运行 make codex-plugin，并按插件 README 安装；桌面发布包请重新安装 RelayA。");
      }
      const run = createCodexRunner({ executable, environment });
      await installCodexPlugin({ marketplaceRoot, run });
      await dialog.showMessageBox(mainWindow, {
        type: "info",
        title: "RelayA Codex 插件",
        message: "RelayA 插件已安装并启用",
        detail: `重启或重新加载使用该配置的 Codex，便可使用 RelayA Skill 和 MCP。\n\nCodex CLI\n${executable}\n\n配置目录\n${codexHome}`,
      });
    } catch (error) {
      await dialog.showMessageBox(mainWindow, {
        type: "error",
        title: "Codex 插件安装失败",
        message: "RelayA 插件安装未完成",
        detail: `${error instanceof Error ? error.message : String(error)}\n\nCodex CLI\n${executable || "未找到"}\n\n配置目录\n${codexHome || "未解析"}`,
      });
    } finally {
      installingCodexPlugin = false;
    }
  }

  function installApplicationMenu() {
    const menu = Menu.buildFromTemplate([
      { role: process.platform === "darwin" ? "appMenu" : "fileMenu", label: "RelayA" },
      { role: "editMenu" },
      { role: "viewMenu" },
      { role: "windowMenu" },
    ]);
    menu.items[0].submenu.insert(1, new MenuItem({
      label: "安装 RelayA 到 Codex…",
      click: () => void installIntoCodex(),
    }));
    Menu.setApplicationMenu(menu);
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

  function compactDiagnostics(value) {
    const lines = String(value || "").split(/\r?\n/).map((line) => line.trim()).filter(Boolean);
    return lines.slice(-3).join("\n").slice(-4000);
  }

  function waitForHealth(port, child, diagnostics) {
    return new Promise((resolve, reject) => {
      const deadline = Date.now() + 15000;
      let timer;
      let settled = false;
      const finish = (error) => {
        if (settled) return;
        settled = true;
        clearTimeout(timer);
        child.removeListener("close", onClose);
        child.removeListener("error", onError);
        if (error) reject(error); else resolve();
      };
      const onClose = (code, signal) => {
        if (quitting) return;
        const reason = signal ? `信号 ${signal}` : `退出码 ${code === null ? "未知" : code}`;
        const detail = compactDiagnostics(diagnostics ? diagnostics() : "");
        finish(new Error(`RelayA 服务提前退出（${reason}）${detail ? `：${detail}` : ""}`));
      };
      const onError = (error) => finish(new Error(`RelayA 服务启动失败：${error.message}`));
      const check = () => {
        if (Date.now() > deadline) {
          finish(new Error("RelayA 服务启动超时"));
          return;
        }
        const request = http.get(`http://127.0.0.1:${port}/api/v1/health`, (response) => {
          response.resume();
          if (response.statusCode === 200) {
            finish();
            return;
          }
          timer = setTimeout(check, 150);
        });
        request.on("error", () => {
          timer = setTimeout(check, 150);
        });
        request.setTimeout(1000, () => request.destroy());
      };
      child.once("close", onClose);
      child.once("error", onError);
      check();
    });
  }

  function requestHubShutdown(endpoint) {
    return new Promise((resolve, reject) => {
      const socket = net.createConnection(endpoint);
      let settled = false;
      let buffer = "";
      const timeout = setTimeout(() => finish(new Error("RelayA 服务关闭请求超时")), 1500);
      const finish = (error) => {
        if (settled) return;
        settled = true;
        clearTimeout(timeout);
        socket.destroy();
        if (error) reject(error); else resolve();
      };
      socket.on("connect", () => {
        socket.write(JSON.stringify({ jsonrpc: "2.0", id: "desktop-shutdown", method: "system.shutdown" }) + "\n");
      });
      socket.on("data", (chunk) => {
        buffer += chunk.toString();
        const boundary = buffer.indexOf("\n");
        if (boundary < 0) return;
        const line = buffer.slice(0, boundary);
        try {
          const response = JSON.parse(line);
          if (response.id !== "desktop-shutdown") throw new Error("RelayA 服务关闭响应 ID 不匹配");
          if (response.error) throw new Error(response.error.message || "RelayA 服务拒绝关闭");
          finish();
        } catch (error) {
          finish(error instanceof Error ? error : new Error(String(error)));
        }
      });
      socket.on("error", (error) => finish(error));
      socket.on("close", () => {
        if (!settled) finish(new Error("RelayA 服务关闭连接已断开"));
      });
    });
  }

  function waitForExit(child, timeoutMs) {
    return new Promise((resolve) => {
      if (child.exitCode !== null || child.signalCode !== null) {
        resolve(true);
        return;
      }
      let settled = false;
      const timeout = setTimeout(() => finish(false), timeoutMs);
      const finish = (exited) => {
        if (settled) return;
        settled = true;
        clearTimeout(timeout);
        child.removeListener("exit", onExit);
        resolve(exited);
      };
      const onExit = () => finish(true);
      child.once("exit", onExit);
    });
  }

  function forceKillProcessTree(child) {
    if (!child.pid) return Promise.resolve();
    if (process.platform !== "win32") {
      try {
        process.kill(-child.pid, "SIGKILL");
      } catch (error) {
        if (error && error.code !== "ESRCH") return Promise.reject(error);
      }
      return Promise.resolve();
    }
    return new Promise((resolve, reject) => {
      const killer = spawn("taskkill", ["/PID", String(child.pid), "/T", "/F"], {
        windowsHide: true,
        stdio: "ignore",
      });
      let settled = false;
      const finish = (error) => {
        if (settled) return;
        settled = true;
        if (error) reject(error); else resolve();
      };
      killer.once("error", finish);
      killer.once("close", (code) => {
        if (code === 0 || code === 128) finish();
        else finish(new Error(`taskkill 终止 RelayA 进程树失败，退出码 ${code}`));
      });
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
    const ipcPath = process.platform === "win32" ? "\\\\.\\pipe\\relaya-hub" : path.join(dataRoot, "relaya.sock");
    const staticDir = resourcePath("frontend");
    fs.mkdirSync(dataRoot, { recursive: true });
    fs.mkdirSync(dataDir, { recursive: true });
    fs.mkdirSync(fileDir, { recursive: true });
    hubIpcPath = ipcPath;

    const port = await findFreePort();
    apiToken = randomBytes(32).toString("hex");
    const args = [
      "-db", dbPath,
      "-ipc", ipcPath,
      "-data-dir", dataDir,
      "-file-dir", fileDir,
      "-static-dir", staticDir,
      "-http", `127.0.0.1:${port}`,
      "-name", "RelayA",
      "-api-token", apiToken,
    ];
    hubProcess = spawn(binary, args, {
      cwd: dataRoot,
      env: buildProviderEnvironment(),
      windowsHide: true,
      detached: process.platform !== "win32",
      stdio: ["ignore", "pipe", "pipe"],
    });
    let hubDiagnostics = "";
    const recordHubOutput = (chunk, writer) => {
      const value = chunk.toString();
      hubDiagnostics = (hubDiagnostics + value).slice(-12000);
      writer(`[relay-hub] ${value}`);
    };
    hubProcess.stdout.on("data", (chunk) => recordHubOutput(chunk, console.log));
    hubProcess.stderr.on("data", (chunk) => recordHubOutput(chunk, console.error));
    await waitForHealth(port, hubProcess, () => hubDiagnostics);
    hubPort = port;
    return port;
  }

  function stopHub() {
    if (stopHubPromise) return stopHubPromise;
    if (!hubProcess) return Promise.resolve();
    const child = hubProcess;
    const endpoint = hubIpcPath;
    stopHubPromise = (async () => {
      try {
        await requestHubShutdown(endpoint);
      } catch (error) {
        console.error("RelayA graceful shutdown failed", error);
      }
      if (!(await waitForExit(child, 5000))) {
        try {
          await forceKillProcessTree(child);
        } catch (error) {
          console.error("RelayA process tree termination failed", error);
          child.kill("SIGKILL");
        }
        await waitForExit(child, 2000);
      }
      if (hubProcess === child) {
        hubProcess = undefined;
        hubPort = undefined;
        hubIpcPath = undefined;
      }
    })().finally(() => {
      stopHubPromise = undefined;
    });
    return stopHubPromise;
  }

	async function createWindow() {
    const devURL = process.env.RELAYA_DEV_URL && process.env.RELAYA_DEV_URL.trim();
    const port = devURL ? undefined : await startHub();
    if (devURL) {
      apiToken = process.env.RELAYA_DEV_API_TOKEN && process.env.RELAYA_DEV_API_TOKEN.trim();
      if (!apiToken) throw new Error("RELAYA_DEV_API_TOKEN is required when RELAYA_DEV_URL is set");
    }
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
        additionalArguments: [`--relaya-api-token=${apiToken}`],
        preload: path.join(__dirname, "preload.cjs"),
      },
    });
    mainWindow.webContents.setWindowOpenHandler(() => ({ action: "deny" }));
	    await mainWindow.loadURL(devURL || `http://127.0.0.1:${port}/`);
    mainWindow.once("ready-to-show", () => mainWindow.show());
	}

	ipcMain.handle(selectProjectDirectoryChannel, async (event) => {
		if (!mainWindow || mainWindow.isDestroyed() || event.sender !== mainWindow.webContents) {
			throw new Error("invalid project directory picker sender");
		}
		const result = await dialog.showOpenDialog(mainWindow, {
			title: "选择项目目录",
			properties: ["openDirectory"],
		});
		if (result.canceled || result.filePaths.length !== 1) return null;
		return result.filePaths[0];
	});

  app.on("second-instance", () => {
    if (mainWindow) {
      if (mainWindow.isMinimized()) mainWindow.restore();
      mainWindow.focus();
    }
  });

  app.whenReady().then(async () => {
    try {
      installApplicationMenu();
      await createWindow();
    } catch (error) {
      console.error(error);
      const message = error instanceof Error ? error.message : String(error);
      const schemaMismatch = message.includes("incompatible sqlite schema");
      const dataDirectory = path.join(app.getPath("userData"), "data");
      await dialog.showMessageBox({
        type: "error",
        title: "RelayA 启动失败",
        message: schemaMismatch ? "本地数据版本与当前 RelayA 不一致" : message,
        detail: schemaMismatch
          ? `当前首版不迁移旧数据库。请先退出 RelayA，备份后将数据目录移走，再重新启动应用：${dataDirectory}\n\n详细错误：${message}`
          : "请重启 RelayA；如果问题持续，请检查本机安全软件是否拦截了应用。",
      });
      app.quit();
    }
  });

  app.on("before-quit", (event) => {
    if (quitting) return;
    event.preventDefault();
    quitting = true;
    void stopHub().finally(() => app.quit());
  });
  app.on("window-all-closed", () => {
    if (process.platform !== "darwin") app.quit();
  });
  app.on("activate", () => {
    if (BrowserWindow.getAllWindows().length === 0) createWindow().catch(console.error);
  });
}
