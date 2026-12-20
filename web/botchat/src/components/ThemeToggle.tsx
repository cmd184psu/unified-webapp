import { THEMES, type Theme } from "../theme";

const LABELS: Record<Theme, string> = {
  puma: "Puma",
  dark: "Dark",
  light: "Light",
};

export function ThemeToggle({
  theme,
  onChange,
}: {
  theme: Theme;
  onChange: (t: Theme) => void;
}) {
  return (
    <div className="theme-toggle" role="group" aria-label="Theme">
      {THEMES.map((t) => (
        <button
          key={t}
          type="button"
          className={t === theme ? "active" : ""}
          aria-pressed={t === theme}
          onClick={() => onChange(t)}
        >
          {LABELS[t]}
        </button>
      ))}
    </div>
  );
}
