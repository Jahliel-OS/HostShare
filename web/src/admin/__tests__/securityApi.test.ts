import { describe, expect, it } from 'vitest';
import { computeCountdownParts } from '../securityApi';

describe('computeCountdownParts', () => {
  it('renders M:SS:CC short display with critical flag under 2 minutes', () => {
    const now = Date.UTC(2026, 11, 28, 12, 0, 0, 0);
    const expires = new Date(now + 95_430).toISOString(); // 1m 35.43s
    const parts = computeCountdownParts(expires, now);

    expect(parts.expired).toBe(false);
    expect(parts.shortDisplay).toBe(true);
    expect(parts.isCritical).toBe(true);
    expect(parts.mins).toBe('1');
    expect(parts.secs).toBe('35');
    expect(parts.centis).toBe('43');
  });

  it('renders HH:MM:SS long display at or above 10 minutes without critical flag', () => {
    const now = Date.UTC(2026, 11, 28, 12, 0, 0, 0);
    const expires = new Date(now + (2 * 3600 + 15 * 60 + 9) * 1000).toISOString();
    const parts = computeCountdownParts(expires, now);

    expect(parts.expired).toBe(false);
    expect(parts.shortDisplay).toBe(false);
    expect(parts.isCritical).toBe(false);
    expect(parts.hours).toBe('02');
    expect(parts.mins).toBe('15');
    expect(parts.secs).toBe('09');
  });

  it('clamps expired timestamps safely to zero', () => {
    const now = Date.UTC(2026, 11, 28, 12, 0, 0, 0);
    const past = new Date(now - 5000).toISOString();
    const parts = computeCountdownParts(past, now);

    expect(parts.expired).toBe(true);
    expect(parts.remainingMs).toBe(0);
    expect(parts.mins).toBe('0');
    expect(parts.secs).toBe('00');
    expect(parts.centis).toBe('00');
  });
});
