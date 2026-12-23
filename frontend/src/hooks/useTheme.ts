import { useState, useEffect, useCallback } from "react";

export type ThemeMode = "dark" | "light" | "system";

export type ThemePreset =
  | "kermitt"
  | "catppuccin"
  | "tokyo-night"
  | "nord"
  | "dracula";

export interface ThemeOption {
  id: ThemePreset;
  name: string;
  previewBg: string;
  previewAccent: string;
  previewCard: string;
}

export const THEME_PRESETS: ThemeOption[] = [
  {
    id: "kermitt",
    name: "Kermitt",
    previewBg: "#0e1715",
    previewAccent: "#62c9d8",
    previewCard: "#14201d",
  },
  {
    id: "catppuccin",
    name: "Catppuccin Mocha",
    previewBg: "#11111b",
    previewAccent: "#cba6f7",
    previewCard: "#181825",
  },
  {
    id: "tokyo-night",
    name: "Tokyo Night",
    previewBg: "#16161e",
    previewAccent: "#7dcfff",
    previewCard: "#1a1b26",
  },
  {
    id: "nord",
    name: "Nord",
    previewBg: "#242933",
    previewAccent: "#88c0d0",
    previewCard: "#2e3440",
  },
  {
    id: "dracula",
    name: "Dracula",
    previewBg: "#1e1f29",
    previewAccent: "#ff92d0",
    previewCard: "#282a36",
  },
];

const STORAGE_KEY_MODE = "kermitt_theme_mode";
const STORAGE_KEY_PRESET = "kermitt_theme_preset";
const STORAGE_KEY_CONTRAST = "kermitt_theme_contrast";

/** Percent of white or black blended into the theme's colours; more would make them all look the same */
export const MAX_CONTRAST = 40;

export function useTheme() {
  const [mode, setMode] = useState<ThemeMode>(() => {
    try {
      const stored = localStorage.getItem(STORAGE_KEY_MODE) as ThemeMode;
      if (stored === "dark" || stored === "light" || stored === "system") {
        return stored;
      }
    } catch {}
    return "dark";
  });

  const [preset, setPreset] = useState<ThemePreset>(() => {
    try {
      const stored = localStorage.getItem(STORAGE_KEY_PRESET);
      if (stored === "slate") return "kermitt";
      if (stored === "tokyonight") return "tokyo-night";
      if (THEME_PRESETS.some((t) => t.id === stored)) {
        return stored as ThemePreset;
      }
    } catch {}
    return "kermitt";
  });

  const [contrast, setContrast] = useState<number>(() => {
    try {
      const stored = Number(localStorage.getItem(STORAGE_KEY_CONTRAST));
      if (stored >= 0 && stored <= MAX_CONTRAST) return stored;
    } catch {}
    return 0;
  });

  // Apply data-theme and data-mode attributes to document root element
  const applyTheme = useCallback((targetMode: ThemeMode, targetPreset: ThemePreset) => {
    const root = document.documentElement;

    let isDark = true;
    if (targetMode === "light") {
      isDark = false;
    } else if (targetMode === "system") {
      isDark = window.matchMedia("(prefers-color-scheme: dark)").matches;
    }

    const effectiveTheme = isDark ? targetPreset : "light";

    root.setAttribute("data-mode", isDark ? "dark" : "light");
    root.setAttribute("data-theme", effectiveTheme);

    if (isDark) {
      root.classList.add("dark");
      root.classList.remove("light");
    } else {
      root.classList.add("light");
      root.classList.remove("dark");
    }
  }, []);

  // Sync when mode or preset changes
  useEffect(() => {
    applyTheme(mode, preset);
    try {
      localStorage.setItem(STORAGE_KEY_MODE, mode);
      localStorage.setItem(STORAGE_KEY_PRESET, preset);
    } catch {}
  }, [mode, preset, applyTheme]);

  useEffect(() => {
    document.documentElement.style.setProperty("--contrast", `${contrast}%`);
    try {
      localStorage.setItem(STORAGE_KEY_CONTRAST, String(contrast));
    } catch {}
  }, [contrast]);

  // Listen for OS system theme change if mode === 'system'
  useEffect(() => {
    if (mode !== "system") return;
    const media = window.matchMedia("(prefers-color-scheme: dark)");
    const handler = () => applyTheme("system", preset);
    media.addEventListener("change", handler);
    return () => media.removeEventListener("change", handler);
  }, [mode, preset, applyTheme]);

  return {
    mode,
    setMode,
    preset,
    setPreset,
    contrast,
    setContrast,
    presets: THEME_PRESETS,
  };
}
