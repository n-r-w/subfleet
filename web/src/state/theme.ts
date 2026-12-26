import { createContext, useCallback, useEffect, useState } from 'react';

export type ThemeMode = 'light' | 'dark';

// The active workbench theme for content that must render in the matching palette.
export const ThemeModeContext = createContext<ThemeMode>('dark');

const THEME_STORAGE_KEY = 'subfleet.web.theme';

function readInitialTheme(): ThemeMode {
  if (typeof window === 'undefined') {
    return 'dark';
  }
  try {
    const stored = window.localStorage.getItem(THEME_STORAGE_KEY);
    if (stored === 'light' || stored === 'dark') {
      return stored;
    }
  } catch {
    // Ignore storage access errors.
  }
  if (typeof window.matchMedia === 'function') {
    return window.matchMedia('(prefers-color-scheme: light)').matches ? 'light' : 'dark';
  }
  return 'dark';
}

export function useThemeMode(): { mode: ThemeMode; toggleTheme: () => void } {
  const [mode, setMode] = useState<ThemeMode>(readInitialTheme);

  useEffect(() => {
    try {
      window.localStorage.setItem(THEME_STORAGE_KEY, mode);
    } catch {
      // Ignore storage write errors.
    }
    if (typeof document !== 'undefined') {
      document.documentElement.dataset.theme = mode;
    }
  }, [mode]);

  const toggleTheme = useCallback(() => {
    setMode((prev) => (prev === 'dark' ? 'light' : 'dark'));
  }, []);

  return { mode, toggleTheme };
}
