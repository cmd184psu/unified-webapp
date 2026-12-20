import { useCallback, useEffect, useState } from "react";

export const THEMES = ["puma", "dark", "light"] as const;
export type Theme = (typeof THEMES)[number];

const STORAGE_KEY = "botchat-theme";
const DEFAULT_THEME: Theme = "puma";

function isTheme(v: string | null): v is Theme {
  return v === "puma" || v === "dark" || v === "light";
}

export function loadTheme(): Theme {
  try {
    const v = localStorage.getItem(STORAGE_KEY);
    if (isTheme(v)) return v;
  } catch {
    /* storage unavailable */
  }
  return DEFAULT_THEME;
}

export function applyTheme(theme: Theme): void {
  document.documentElement.setAttribute("data-theme", theme);
}

export function useTheme(): [Theme, (t: Theme) => void] {
  const [theme, setTheme] = useState<Theme>(loadTheme);

  useEffect(() => {
    applyTheme(theme);
    try {
      localStorage.setItem(STORAGE_KEY, theme);
    } catch {
      /* storage unavailable */
    }
  }, [theme]);

  const set = useCallback((t: Theme) => setTheme(t), []);
  return [theme, set];
}
