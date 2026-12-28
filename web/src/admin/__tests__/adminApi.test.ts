import { describe, expect, it } from 'vitest';
import {
  bpsToMbps,
  computeThrottlePercent,
  formatCount,
  formatRateBPS,
  mbpsToBps,
  splitRateBPS,
} from '../api';

describe('admin telemetry formatting helpers', () => {
  it('formats zero, standard, and high-digit byte rates cleanly', () => {
    expect(splitRateBPS(0)).toEqual({ value: '0', unit: 'B/S' });
    expect(splitRateBPS(-123)).toEqual({ value: '0', unit: 'B/S' });
    expect(formatRateBPS(4 * 1024 * 1024)).toBe('4.00 MB/S');
    expect(formatRateBPS(12.5 * 1024 * 1024 * 1024)).toBe('12.50 GB/S');
    expect(formatRateBPS(512 * 1024 * 1024)).toBe('512.0 MB/S');
  });

  it('converts MB/s <-> bytes/sec accurately', () => {
    expect(mbpsToBps(0)).toBe(0);
    expect(mbpsToBps(10)).toBe(10 * 1024 * 1024);
    expect(bpsToMbps(10 * 1024 * 1024)).toBe(10);
    expect(bpsToMbps(5.5 * 1024 * 1024)).toBe(5.5);
  });

  it('computes utilization percentage clamped between 0 and 100', () => {
    expect(computeThrottlePercent(0, 10 * 1024 * 1024)).toBe(0);
    expect(computeThrottlePercent(5 * 1024 * 1024, 10 * 1024 * 1024)).toBe(50);
    expect(computeThrottlePercent(20 * 1024 * 1024, 10 * 1024 * 1024)).toBe(100);
    expect(computeThrottlePercent(50 * 1024 * 1024, 0)).toBe(50);
  });

  it('formats large integer counts with grouping separators', () => {
    expect(formatCount(0)).toBe('0');
    expect(formatCount(42)).toBe('42');
    expect(formatCount(1_234_567)).toBe('1,234,567');
  });
});
