import { create } from "zustand";
import { useSyncExternalStore } from "react";

export type Appearance = "system" | "light" | "dark";
const appearanceKey = "suxuan.appearance";

function storedAppearance(): Appearance {
  const saved = globalThis.localStorage?.getItem(appearanceKey);
  return saved === "dark" || saved === "light" ? saved : "system";
}

export const useAppearance = create<{
  appearance: Appearance;
  setAppearance: (appearance: Appearance) => void;
}>((set) => ({
  appearance: storedAppearance(),
  setAppearance: (appearance) => {
    globalThis.localStorage.setItem(appearanceKey, appearance);
    set({ appearance });
  },
}));

const scheme = "(prefers-color-scheme: dark)";
function subscribeToScheme(notify: () => void) {
  const media = window.matchMedia(scheme);
  media.addEventListener("change", notify);
  return () => media.removeEventListener("change", notify);
}
export function useResolvedAppearance() {
  const preference = useAppearance((state) => state.appearance);
  const dark = useSyncExternalStore(
    subscribeToScheme,
    () => window.matchMedia(scheme).matches,
    () => false,
  );
  return preference === "system" ? (dark ? "dark" : "light") : preference;
}
