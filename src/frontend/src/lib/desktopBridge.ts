export interface RelayADesktopBridge {
  packaged: boolean;
  selectProjectDirectory: () => Promise<string | null>;
}

function getDesktopBridge(): RelayADesktopBridge | undefined {
  return (window as typeof window & { relayaDesktop?: RelayADesktopBridge })
    .relayaDesktop;
}

export function hasProjectDirectoryPicker(): boolean {
  return Boolean(getDesktopBridge()?.selectProjectDirectory);
}

export function selectProjectDirectory(): Promise<string | null> {
  const bridge = getDesktopBridge();
  if (!bridge?.selectProjectDirectory) {
    return Promise.reject(
      new Error("native project directory picker is unavailable"),
    );
  }
  return bridge.selectProjectDirectory();
}
