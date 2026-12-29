import { useEffect, useState } from 'react';

// Preferences remain usable for the current tab if storage is disabled.
export function usePreference<T extends string>(key: string, fallback: T, alternative: T) {
  return useStoredValue<T>(key, fallback, (raw) => (raw === alternative ? alternative : fallback));
}

/** Persists a browser-local choice, optionally observing changes from other tabs. */
export function useStoredValue<T>(
  key: string,
  fallback: T,
  parse: (raw: string) => T,
  serialize: (value: T) => string = String,
  syncTabs = false,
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
  useEffect(() => {
    if (!syncTabs) return;
    function sync(event: StorageEvent) {
      if (event.storageArea !== localStorage || (event.key !== key && event.key !== null)) return;
      setValue(event.newValue === null ? fallback : parse(event.newValue));
    }
    window.addEventListener('storage', sync);
    return () => window.removeEventListener('storage', sync);
  }, [fallback, key, parse, syncTabs]);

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
