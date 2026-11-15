const { contextBridge, ipcRenderer } = require("electron");

const tokenArgument = process.argv.find((value) => value.startsWith("--relaya-api-token="));
const apiToken = tokenArgument ? tokenArgument.slice("--relaya-api-token=".length) : "";

contextBridge.exposeInMainWorld("relayaDesktop", {
  packaged: !process.defaultApp,
  selectProjectDirectory: () => ipcRenderer.invoke("relaya:select-project-directory"),
});

contextBridge.exposeInMainWorld("__RELAYA_API_TOKEN__", apiToken);
