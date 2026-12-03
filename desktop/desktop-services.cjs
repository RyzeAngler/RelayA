const { createProviderEnvironmentResolver } = require("./provider-environment.cjs");
const { createServiceManager } = require("./service-manager.cjs");

function createDesktopServices(options) {
  const buildProviderEnvironment = createProviderEnvironmentResolver(options.buildProviderEnvironment);
  const managers = {
    hub: createServiceManager({ ...options, buildProviderEnvironment, name: "hub" }),
    studio: createServiceManager({ ...options, buildProviderEnvironment, name: "studio" }),
  };
  const listeners = new Set();
  let origin;
  let externalHub;
  function getState() {
    return { hub: externalHub ? { ...externalHub } : managers.hub.getState(), studio: managers.studio.getState() };
  }
  function broadcast() {
    for (const listener of listeners) listener(getState());
  }
  for (const manager of Object.values(managers)) manager.onStateChange(broadcast);
  return {
    getState,
    onStateChange(listener) { listeners.add(listener); return () => listeners.delete(listener); },
    start(uiOrigin, external) {
      origin = uiOrigin;
      externalHub = external;
      broadcast();
      return Promise.allSettled([
        external ? Promise.resolve() : managers.hub.start(origin),
        managers.studio.start(origin),
      ]);
    },
    async restart(name) {
      if (!Object.hasOwn(managers, name)) throw new Error("invalid service name");
      if (name === "hub" && externalHub) throw new Error("外部开发服务请在终端重启");
      try { await managers[name].restart(origin); }
      catch (error) {
        // Failure is returned as a complete snapshot so the renderer can show diagnostics.
        if (managers[name].getState().status !== "failed") throw error;
      }
      return getState();
    },
    async stop() {
      const results = await Promise.allSettled(Object.values(managers).map((manager) => manager.stop()));
      const errors = results.filter((result) => result.status === "rejected").map((result) => result.reason);
      if (errors.length) throw new AggregateError(errors, "服务关闭失败");
    },
  };
}

module.exports = { createDesktopServices };
