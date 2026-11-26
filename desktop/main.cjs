const { app, BrowserWindow, dialog, ipcMain, Menu, MenuItem } = require("electron");
const fs = require("node:fs");
const path = require("node:path");
const { buildProviderEnvironment } = require("./provider-environment.cjs");
const {
  createCodexRunner,
  installCodexPlugin,
  resolveCodexExecutable,
} = require("./codex-plugin.cjs");
const { createHubProcessManager } = require("./hub-process.cjs");
const { createWindowManager } = require("./window-manager.cjs");

app.setName("RelayA");

const hasSingleInstance = app.requestSingleInstanceLock();
if (!hasSingleInstance) {
  app.quit();
} else {
  let isQuitting = false;
  let isInstallingCodexPlugin = false;

  function resourcePath(...parts) {
    const root = app.isPackaged
      ? process.resourcesPath
      : path.join(__dirname, "resources");
    return path.join(root, ...parts);
  }

  const hubManager = createHubProcessManager({
    app,
    resourcePath,
    buildProviderEnvironment,
    isQuitting: () => isQuitting,
  });

  const windowManager = createWindowManager({
    BrowserWindow,
    dialog,
    ipcMain,
    preloadPath: path.join(__dirname, "preload.cjs"),
  });

  async function installIntoCodex() {
    if (isInstallingCodexPlugin) return;
    isInstallingCodexPlugin = true;
    let executable;
    let codexHome;
    try {
      const environment = buildProviderEnvironment();
      // An explicit Desktop launch profile takes precedence over shell startup files.
      for (const key of ["CODEX_HOME", "RELAYA_CODEX_PATH"]) {
        if (process.env[key]) environment[key] = process.env[key];
      }
      if (environment.CODEX_HOME && !path.isAbsolute(environment.CODEX_HOME)) {
        throw new Error(
          "CODEX_HOME 必须是绝对路径。请在启动 RelayA 时指定目标 Codex 配置目录的完整路径。",
        );
      }
      codexHome =
        environment.CODEX_HOME || path.join(app.getPath("home"), ".codex");
      executable = resolveCodexExecutable(environment);
      const marketplaceRoot = resourcePath("codex-plugin");
      if (
        !fs.existsSync(
          path.join(marketplaceRoot, ".agents", "plugins", "marketplace.json"),
        )
      ) {
        throw new Error(
          "找不到已构建的 RelayA Codex 插件。源码开发请先运行 make codex-plugin，并按插件 README 安装；桌面发布包请重新安装 RelayA。",
        );
      }
      const run = createCodexRunner({ executable, environment });
      await installCodexPlugin({ marketplaceRoot, run });
      await dialog.showMessageBox(windowManager.getWindow(), {
        type: "info",
        title: "RelayA Codex 插件",
        message: "RelayA 插件已安装并启用",
        detail: `重启或重新加载使用该配置的 Codex，便可使用 RelayA Skill 和 MCP。\n\nCodex CLI\n${executable}\n\n配置目录\n${codexHome}`,
      });
    } catch (error) {
      await dialog.showMessageBox(windowManager.getWindow(), {
        type: "error",
        title: "Codex 插件安装失败",
        message: "RelayA 插件安装未完成",
        detail: `${error instanceof Error ? error.message : String(error)}\n\nCodex CLI\n${executable || "未找到"}\n\n配置目录\n${codexHome || "未解析"}`,
      });
    } finally {
      isInstallingCodexPlugin = false;
    }
  }

  function installApplicationMenu() {
    const menu = Menu.buildFromTemplate([
      {
        role: process.platform === "darwin" ? "appMenu" : "fileMenu",
        label: "RelayA",
      },
      { role: "editMenu" },
      { role: "viewMenu" },
      { role: "windowMenu" },
    ]);
    menu.items[0].submenu.insert(
      1,
      new MenuItem({
        label: "安装 RelayA 到 Codex…",
        click: () => void installIntoCodex(),
      }),
    );
    Menu.setApplicationMenu(menu);
  }

  async function launchWindow() {
    const devUrl =
      process.env.RELAYA_DEV_URL && process.env.RELAYA_DEV_URL.trim();
    if (devUrl) {
      const devToken =
        process.env.RELAYA_DEV_API_TOKEN &&
        process.env.RELAYA_DEV_API_TOKEN.trim();
      if (!devToken) {
        throw new Error(
          "RELAYA_DEV_API_TOKEN is required when RELAYA_DEV_URL is set",
        );
      }
      await windowManager.open({ url: devUrl, apiToken: devToken });
      return;
    }
    const { port, apiToken } = await hubManager.start();
    await windowManager.open({
      url: `http://127.0.0.1:${port}/`,
      apiToken,
    });
  }

  windowManager.registerIpcHandlers();

  app.on("second-instance", () => windowManager.focus());

  app.whenReady().then(async () => {
    try {
      installApplicationMenu();
      await launchWindow();
    } catch (error) {
      console.error(error);
      const message = error instanceof Error ? error.message : String(error);
      const isSchemaMismatch = message.includes("incompatible sqlite schema");
      const dataDirectory = path.join(app.getPath("userData"), "data");
      await dialog.showMessageBox({
        type: "error",
        title: "RelayA 启动失败",
        message: isSchemaMismatch
          ? "本地数据版本与当前 RelayA 不一致"
          : message,
        detail: isSchemaMismatch
          ? `当前首版不迁移旧数据库。请先退出 RelayA，备份后将数据目录移走，再重新启动应用：${dataDirectory}\n\n详细错误：${message}`
          : "请重启 RelayA；如果问题持续，请检查本机安全软件是否拦截了应用。",
      });
      app.quit();
    }
  });

  app.on("before-quit", (event) => {
    if (isQuitting) return;
    event.preventDefault();
    isQuitting = true;
    void hubManager.stop().finally(() => app.quit());
  });
  app.on("window-all-closed", () => {
    if (process.platform !== "darwin") app.quit();
  });
  app.on("activate", () => {
    if (BrowserWindow.getAllWindows().length === 0) {
      launchWindow().catch(console.error);
    }
  });
}
