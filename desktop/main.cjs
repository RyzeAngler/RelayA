const { app, BrowserWindow, dialog, ipcMain, shell, Menu, MenuItem, nativeImage, Notification, powerSaveBlocker, Tray } = require("electron");
const fs = require("node:fs");
const path = require("node:path");
const { buildProviderEnvironment, createProviderEnvironmentResolver } = require("./provider-environment.cjs");
const {
  createCodexRunner,
  installCodexPlugin,
  resolveCodexExecutable,
} = require("./codex-plugin.cjs");
const { developmentAddress, installShutdownHandlers } = require("./runtime-policy.cjs");
const { createDesktopServices } = require("./desktop-services.cjs");
const { createUiServer } = require("./ui-server.cjs");
const { createWindowManager } = require("./window-manager.cjs");

app.setName("Suxuan");
if (process.platform === "win32") app.setAppUserModelId("com.suxuan.desktop");
const userDataDirectory = app.commandLine.getSwitchValue("user-data-dir");
if (userDataDirectory) {
  if (!path.isAbsolute(userDataDirectory)) throw new Error("--user-data-dir must be an absolute path");
  fs.mkdirSync(userDataDirectory, { recursive: true });
  app.setPath("userData", userDataDirectory);
}

const hasSingleInstance = app.requestSingleInstanceLock();
if (!hasSingleInstance) {
  app.quit();
} else {
  let isQuitting = false;
  let isInstallingCodexPlugin = false;
  let tray;
  let powerBlockerID;

  function resourcePath(...parts) {
    const root = app.isPackaged
      ? process.resourcesPath
      : path.join(__dirname, "resources");
    return path.join(root, ...parts);
  }

  const providerEnvironment = createProviderEnvironmentResolver(buildProviderEnvironment);
  const services = createDesktopServices({
    app,
    resourcePath,
    buildProviderEnvironment: providerEnvironment,
    isQuitting: () => isQuitting,
  });

  const uiServer = createUiServer({ rootDirectory: resourcePath("frontend") });

  const iconPath = resourcePath("icons", "icon.png");
  const windowManager = createWindowManager({
    BrowserWindow,
    Notification,
    dialog,
    iconPath,
    ipcMain,
    isQuitting: () => isQuitting,
    shell, userDataDir: app.getPath("userData"),
    preloadPath: path.join(__dirname, "preload.cjs"),
    services,
  });

  async function installIntoCodex() {
    if (isInstallingCodexPlugin) return;
    isInstallingCodexPlugin = true;
    let executable;
    let codexHome;
    try {
      const environment = await providerEnvironment();
      // An explicit Desktop launch profile takes precedence over shell startup files.
      for (const key of ["CODEX_HOME", "SUXUAN_CODEX_PATH"]) {
        if (process.env[key]) environment[key] = process.env[key];
      }
      if (environment.CODEX_HOME && !path.isAbsolute(environment.CODEX_HOME)) {
        throw new Error(
          "CODEX_HOME 必须是绝对路径。请在启动 Suxuan 时指定目标 Codex 配置目录的完整路径。",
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
          "找不到已构建的 Suxuan Codex 插件。源码开发请先运行 make codex-plugin，并按插件 README 安装；桌面发布包请重新安装 Suxuan。",
        );
      }
      const run = createCodexRunner({ executable, environment });
      await installCodexPlugin({ marketplaceRoot, run });
      await dialog.showMessageBox(windowManager.getWindow(), {
        type: "info",
        title: "Suxuan Codex 插件",
        message: "Suxuan 插件已安装并启用",
        detail: `重启或重新加载使用该配置的 Codex，便可使用 Suxuan Skill 和 MCP。\n\nCodex CLI\n${executable}\n\n配置目录\n${codexHome}`,
      });
    } catch (error) {
      await dialog.showMessageBox(windowManager.getWindow(), {
        type: "error",
        title: "Codex 插件安装失败",
        message: "Suxuan 插件安装未完成",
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
        label: "Suxuan",
      },
      { role: "editMenu" },
      { role: "viewMenu" },
      { role: "windowMenu" },
    ]);
    menu.items[0].submenu.insert(
      1,
      new MenuItem({
        label: "安装 Suxuan 到 Codex…",
        click: () => void installIntoCodex(),
      }),
    );
    Menu.setApplicationMenu(menu);
  }

  let launchingWindow;
  function launchWindow() {
    if (!launchingWindow) launchingWindow = openWindow().finally(() => { launchingWindow = undefined; });
    return launchingWindow;
  }

  function showWindow() {
    if (isQuitting || !app.isReady()) return;
    if (windowManager.getWindow()) windowManager.focus();
    else launchWindow().catch((error) => console.error("Suxuan window open failed", error));
  }

  function releasePowerBlocker() {
    if (powerBlockerID !== undefined) {
      powerSaveBlocker.stop(powerBlockerID);
      powerBlockerID = undefined;
    }
  }

  function installTray() {
    const image = nativeImage.createFromPath(iconPath);
    if (image.isEmpty()) throw new Error("无法加载 Suxuan 托盘图标");
    tray = new Tray(image.resize({ width: process.platform === "darwin" ? 18 : 24 }));
    tray.setToolTip("Suxuan");
    tray.setContextMenu(Menu.buildFromTemplate([
      { label: "打开 Suxuan", click: showWindow },
      { label: "防休眠保活", type: "checkbox", checked: false, click(item) {
        if (isQuitting) return;
        if (!item.checked) releasePowerBlocker();
        else if (powerBlockerID === undefined) powerBlockerID = powerSaveBlocker.start("prevent-app-suspension");
      } },
      { type: "separator" },
      { label: "退出 Suxuan", click: () => app.quit() },
    ]));
  }
  async function openWindow() {
    if (isQuitting) return;
    const development = developmentAddress({ isPackaged: app.isPackaged });
    const address = development?.address || await uiServer.start();
    if (isQuitting) return;
    // Backend failures publish independent service states; the window has its own host.
    void services.start(address.origin, development?.externalHub).then((results) => {
      for (const result of results) {
        if (result.status === "rejected") console.error("Suxuan service startup failed", result.reason);
      }
    }).catch((error) => console.error("Suxuan service orchestration failed", error));
    await windowManager.open({ url: address.url });
  }

  windowManager.registerIpcHandlers();

  app.on("second-instance", showWindow);

  app.whenReady().then(async () => {
    try {
      if (isQuitting) return;
      if (!app.isPackaged && process.platform === "darwin" && fs.existsSync(iconPath)) {
        app.dock?.setIcon(iconPath);
      }
      installApplicationMenu();
      installTray();
      await launchWindow();
    } catch (error) {
      console.error(error);
      const message = error instanceof Error ? error.message : String(error);
      await dialog.showMessageBox({
        type: "error",
        title: "Suxuan 启动失败",
        message,
        detail: "请重启 Suxuan；如果问题持续，请检查本机安全软件是否拦截了应用。",
      });
      app.quit();
    }
  });

  installShutdownHandlers({ app, services, uiServer, onQuitting: () => {
    isQuitting = true;
    releasePowerBlocker();
    tray?.destroy();
  } });
  app.on("activate", showWindow);
}
