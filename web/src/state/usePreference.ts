import { useState } from 'react';

// Preferences remain usable for the current tab if storage is disabled.
export function usePreference<T extends string>(key: string, fallback: T, alternative: T) {
  const [value, setValue] = useState<T>(() => {
    try {
      if (localStorage.getItem(key) === alternative) return alternative;
    } catch {
      /* Use the default. */
    }
    return fallback;
  });
  function update(next: T) {
    setValue(next);
    try {
      localStorage.setItem(key, next);
    } catch {
      /* Keep the in-memory choice. */
    }
  }
  return [value, update] as const;
}
