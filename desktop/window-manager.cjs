const selectProjectDirectoryChannel = "relaya:select-project-directory";

function createWindowManager({
  BrowserWindow,
  dialog,
  ipcMain,
  preloadPath,
}) {
  let mainWindow;

  function registerIpcHandlers() {
    ipcMain.handle(selectProjectDirectoryChannel, async (event) => {
      if (
        !mainWindow ||
        mainWindow.isDestroyed() ||
        event.sender !== mainWindow.webContents
      ) {
        throw new Error("invalid project directory picker sender");
      }
      const result = await dialog.showOpenDialog(mainWindow, {
        title: "选择项目目录",
        properties: ["openDirectory"],
      });
      if (result.canceled || result.filePaths.length !== 1) return null;
      return result.filePaths[0];
    });
  }

  async function open({ url, apiToken }) {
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
        preload: preloadPath,
      },
    });
    mainWindow.webContents.setWindowOpenHandler(() => ({ action: "deny" }));
    await mainWindow.loadURL(url);
    mainWindow.once("ready-to-show", () => mainWindow.show());
    return mainWindow;
  }

  function focus() {
    if (!mainWindow) return;
    if (mainWindow.isMinimized()) mainWindow.restore();
    mainWindow.focus();
  }

  function getWindow() {
    return mainWindow;
  }

  return { focus, getWindow, open, registerIpcHandlers };
}

module.exports = { createWindowManager, selectProjectDirectoryChannel };
