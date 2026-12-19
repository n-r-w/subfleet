import { useState } from 'react';

// Preferences remain usable for the current tab if storage is disabled.
export function usePreference<T extends string>(key: string, fallback: T, alternative: T) {
  return useStoredValue<T>(key, fallback, (raw) => (raw === alternative ? alternative : fallback));
}

export function useStoredValue<T>(
  key: string,
  fallback: T,
  parse: (raw: string) => T,
  serialize: (value: T) => string = String,
) {
  const [value, setValue] = useState<T>(() => {
    try {
      const raw = localStorage.getItem(key);
      if (raw !== null) return parse(raw);
    } catch {
      /* Use the default. */
    }
    return fallback;
  });
  function update(next: T) {
    setValue(next);
    try {
      localStorage.setItem(key, serialize(next));
    } catch {
      /* Keep the in-memory choice. */
    }
  }
  return [value, update] as const;
}
