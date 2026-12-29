import { describe, expect, it } from 'vitest';
import {
  CLIENT_THEME_STORAGE_KEY,
  DEFAULT_CLIENT_THEME,
  isEvaTheme,
  loadClientTheme,
  saveClientTheme,
} from '../theme';

describe('client EVA-UI theme persistence', () => {
  it('validates supported EVA themes', () => {
    expect(isEvaTheme('original')).toBe(true);
    expect(isEvaTheme('modern')).toBe(true);
    expect(isEvaTheme('mono')).toBe(true);
    expect(isEvaTheme('amber')).toBe(false);
    expect(isEvaTheme('')).toBe(false);
    expect(isEvaTheme(null)).toBe(false);
  });

  it('defaults to original and persists original, modern, and mono selections', () => {
    const map = new Map<string, string>();
    const storage = {
      getItem: (k: string) => map.get(k) ?? null,
      setItem: (k: string, v: string) => {
        map.set(k, v);
      },
    };

    expect(loadClientTheme(storage)).toBe(DEFAULT_CLIENT_THEME);

    saveClientTheme('modern', storage);
    expect(map.get(CLIENT_THEME_STORAGE_KEY)).toBe('modern');
    expect(loadClientTheme(storage)).toBe('modern');

    saveClientTheme('mono', storage);
    expect(loadClientTheme(storage)).toBe('mono');

    saveClientTheme('original', storage);
    expect(loadClientTheme(storage)).toBe('original');
  });

  it('falls back to original on corrupt values or throwing storage', () => {
    const badStorage = {
      getItem: () => 'neon-green',
      setItem: () => {},
    };
    expect(loadClientTheme(badStorage)).toBe('original');

    const throwingStorage = {
      getItem: () => {
        throw new Error('blocked');
      },
      setItem: () => {
        throw new Error('blocked');
      },
    };
    expect(loadClientTheme(throwingStorage)).toBe('original');
    expect(() => saveClientTheme('mono', throwingStorage)).not.toThrow();
    expect(loadClientTheme(null)).toBe('original');
  });
});
