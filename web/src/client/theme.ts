import type { EvaTheme } from '@/components/evangelion/theme';

export const CLIENT_THEME_STORAGE_KEY = 'hostshare.client.evaTheme';
export const DEFAULT_CLIENT_THEME: EvaTheme = 'original';

interface StorageLike {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
}

export function isEvaTheme(value: unknown): value is EvaTheme {
  return value === 'original' || value === 'modern' || value === 'mono';
}

function getDefaultStorage(): StorageLike | null {
  try {
    if (typeof window !== 'undefined' && window.localStorage) {
      return window.localStorage;
    }
  } catch {
    // Ignore restricted storage contexts.
  }
  return null;
}

export function loadClientTheme(storage?: StorageLike | null): EvaTheme {
  const store = storage === undefined ? getDefaultStorage() : storage;
  if (!store) {
    return DEFAULT_CLIENT_THEME;
  }
  try {
    const raw = store.getItem(CLIENT_THEME_STORAGE_KEY);
    if (isEvaTheme(raw)) {
      return raw;
    }
  } catch {
    // Fall back to default theme when storage access fails.
  }
  return DEFAULT_CLIENT_THEME;
}

export function saveClientTheme(theme: EvaTheme, storage?: StorageLike | null): void {
  const store = storage === undefined ? getDefaultStorage() : storage;
  if (!store) {
    return;
  }
  try {
    store.setItem(CLIENT_THEME_STORAGE_KEY, theme);
  } catch {
    // Ignore storage quota/privacy failures.
  }
}
