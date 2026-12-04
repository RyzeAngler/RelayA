import { useAppearance, useResolvedAppearance } from "../../state/appearance";
export function AppearanceSetting() {
  const setAppearance = useAppearance((state) => state.setAppearance);
  const active = useResolvedAppearance();
  return (
    <div className="settings-row">
      <span>界面外观</span>
      <div className="theme-choices">
        {(["light", "dark"] as const).map((theme) => (
          <button
            type="button"
            key={theme}
            className="btn-secondary"
            aria-pressed={active === theme}
            onClick={() => setAppearance(theme)}
          >
            {theme === "light" ? "浅色" : "深色"}
          </button>
        ))}
      </div>
    </div>
  );
}
