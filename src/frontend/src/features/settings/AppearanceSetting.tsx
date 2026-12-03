import { useAppearance } from "../../state/appearance";

export function AppearanceSetting() {
  const { appearance, setAppearance } = useAppearance();
  return (
    <label className="surface v3-appearance-setting">
      <span>外观</span>
      <select
        aria-label="外观"
        value={appearance}
        onChange={({ target }) => {
          const { value } = target;
          if (value === "system" || value === "light" || value === "dark")
            setAppearance(value);
        }}
      >
        <option value="system">跟随系统</option>
        <option value="light">浅色</option>
        <option value="dark">深色</option>
      </select>
    </label>
  );
}
