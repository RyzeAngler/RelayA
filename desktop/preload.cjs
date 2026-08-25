const { contextBridge } = require("electron");

contextBridge.exposeInMainWorld("relayaDesktop", {
  packaged: true,
});
