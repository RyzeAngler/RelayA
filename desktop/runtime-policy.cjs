function developmentAddress({ isPackaged, environment = process.env }) {
  if (isPackaged || !environment.SUXUAN_DEV_URL?.trim()) return null;
  const parsed = new URL(environment.SUXUAN_DEV_URL.trim());
  if (parsed.protocol !== "http:" || parsed.username || parsed.password
    || !["127.0.0.1", "localhost", "[::1]"].includes(parsed.hostname)) {
    throw new Error("SUXUAN_DEV_URL must use loopback HTTP without user information");
  }
  const token = environment.SUXUAN_DEV_API_TOKEN?.trim();
  return {
    address: { url: parsed.href, origin: parsed.origin },
    externalHub: token ? { status: "ready", baseUrl: parsed.origin, apiToken: token, diagnostics: "", pid: 0 } : undefined,
  };
}

function installShutdownHandlers({ app, services, uiServer, onQuitting, signals = process, report = console.error }) {
  let pending;
  let complete = false;
  function shutdown() {
    if (pending) return pending;
    onQuitting();
    pending = Promise.allSettled([services.stop(), uiServer.stop()]).then((results) => {
      for (const result of results) if (result.status === "rejected") report("Suxuan shutdown failed", result.reason);
      complete = true;
      app.quit();
    });
    return pending;
  }
  app.on("before-quit", (event) => {
    if (complete) return;
    event.preventDefault();
    void shutdown();
  });
  for (const signal of ["SIGINT", "SIGTERM"]) signals.on(signal, () => { void shutdown(); });
  return { shutdown };
}

module.exports = { developmentAddress, installShutdownHandlers };
