import { useEffect, type Dispatch, type SetStateAction } from "react";
import { useAppearance, useResolvedAppearance } from "../state/appearance";
import { useWorkspace } from "../state/workspace";
import { useStudioWorkspace } from "../state/studioWorkspace";

type Toggle = Dispatch<SetStateAction<boolean>>;

export function useWorkspaceShortcuts(
  setPalette: Toggle,
  setCollapsed?: Toggle,
) {
  const appearance = useAppearance((state) => state.appearance);
  const theme = useResolvedAppearance();
  useEffect(() => {
    document.documentElement.dataset.appearance = appearance;
    document.documentElement.dataset.theme = theme;
  }, [appearance, theme]);
  useEffect(() => {
    const beforeUnload = (event: BeforeUnloadEvent) => {
      if (useWorkspace.getState().settingsDirty) event.preventDefault();
    };
    const pointer = () => {
      document.documentElement.dataset.input = "pointer";
    };
    const keyboard = (event: KeyboardEvent) => {
      if (["Tab", "Enter", "Escape"].includes(event.key))
        document.documentElement.dataset.input = "keyboard";
      if (
        (!event.metaKey &&
          event.target instanceof Element &&
          event.target.closest(".xterm")) ||
        event.repeat ||
        event.isComposing ||
        !(event.metaKey || event.ctrlKey)
      )
        return;
      const key = event.key.toLowerCase();
      if (key === "k" || (key === "b" && setCollapsed)) {
        event.preventDefault();
        (key === "k" ? setPalette : setCollapsed)?.((value) => !value);
      }
      if (key === "j" && useWorkspace.getState().page === "studio") {
        const studio = useStudioWorkspace.getState();
        if (studio.roomID && studio.roomCreation === null) {
          event.preventDefault();
          studio.setMode(studio.mode === "terminal" ? "chat" : "terminal");
        }
      }
    };
    window.addEventListener("beforeunload", beforeUnload);
    window.addEventListener("pointerdown", pointer);
    window.addEventListener("keydown", keyboard);
    return () => {
      window.removeEventListener("beforeunload", beforeUnload);
      window.removeEventListener("pointerdown", pointer);
      window.removeEventListener("keydown", keyboard);
    };
  }, [setPalette, setCollapsed]);
}
