export type ServiceName = "hub" | "studio";
export type ServiceStatus =
  | "stopped"
  | "starting"
  | "ready"
  | "failed"
  | "stopping";

export interface ServiceState {
  status: ServiceStatus;
  baseUrl: string;
  apiToken: string;
  diagnostics: string;
  databasePath?: string;
}

export type ServicesState = Record<ServiceName, ServiceState>;

export interface DesktopServicesBridge {
  getState: () => Promise<ServicesState>;
  restart: (service: ServiceName) => Promise<ServicesState>;
  onStateChange: (listener: (state: ServicesState) => void) => () => void;
}

export interface FilePickerOptions {
  title?: string;
  defaultPath?: string;
}

export interface DirectoryPickerOptions extends FilePickerOptions {
  allowCreate?: boolean;
}

export interface SuxuanDesktopBridge {
  packaged: boolean;
  notify: (run: {
    status: "completed" | "failed";
    title: string;
  }) => Promise<boolean>;
  selectDirectory?: (
    options?: DirectoryPickerOptions,
  ) => Promise<string | null>;
  selectFile?: (options?: FilePickerOptions) => Promise<string | null>;
  openAdapterDirectory?: () => Promise<string>;
  services?: DesktopServicesBridge;
}

export function getDesktopBridge(): SuxuanDesktopBridge | undefined {
  return (window as typeof window & { suxuanDesktop?: SuxuanDesktopBridge })
    .suxuanDesktop;
}

export function hasProjectDirectoryPicker(): boolean {
  return Boolean(getDesktopBridge()?.selectDirectory);
}

export function selectProjectDirectory(): Promise<string | null> {
  const bridge = getDesktopBridge();
  if (!bridge?.selectDirectory) {
    return Promise.reject(
      new Error("native project directory picker is unavailable"),
    );
  }
  return bridge.selectDirectory({ title: "选择项目目录" });
}
