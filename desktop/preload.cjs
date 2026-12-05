const { contextBridge, ipcRenderer } = require("electron");

contextBridge.exposeInMainWorld("suxuanDesktop", {
  packaged: !process.defaultApp,
  notify: (details) => ipcRenderer.invoke("suxuan:notify", details),
  selectDirectory: (options) => ipcRenderer.invoke("suxuan:select-directory", options),
  selectFile: (options) => ipcRenderer.invoke("suxuan:select-file", options),
  openAdapterDirectory: () => ipcRenderer.invoke("suxuan:open-adapter-directory"),
  services: {
    getState: () => ipcRenderer.invoke("suxuan:services:get-state"),
    restart: (name) => ipcRenderer.invoke("suxuan:services:restart", name),
    onStateChange: (callback) => {
      if (typeof callback !== "function") throw new TypeError("callback must be a function");
      const listener = (_event, state) => callback(state);
      ipcRenderer.on("suxuan:services:state-change", listener);
      return () => ipcRenderer.removeListener("suxuan:services:state-change", listener);
    },
  },
});
