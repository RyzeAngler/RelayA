/// <reference types="vite/client" />

interface ImportMetaEnv {
  readonly VITE_SUXUAN_STUDIO_API_BASE?: string;
  readonly VITE_SUXUAN_STUDIO_API_TOKEN?: string;
  readonly VITE_SUXUAN_API_BASE?: string;
  readonly VITE_SUXUAN_API_TOKEN?: string;
}

interface ImportMeta {
  readonly env: ImportMetaEnv;
}
