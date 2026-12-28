import { describe, expect, it } from 'vitest';
import { computeBackoffMs, isHostStatusEvent } from '../../shared/ws';

describe('computeBackoffMs', () => {
  it('scales exponentially and caps at maxMs', () => {
    expect(computeBackoffMs(0, { jitterRatio: 0 })).toBe(500);
    expect(computeBackoffMs(1, { jitterRatio: 0 })).toBe(1000);
    expect(computeBackoffMs(2, { jitterRatio: 0 })).toBe(2000);
    expect(computeBackoffMs(3, { jitterRatio: 0 })).toBe(4000);
    expect(computeBackoffMs(4, { jitterRatio: 0 })).toBe(8000);
    expect(computeBackoffMs(10, { jitterRatio: 0 })).toBe(15000);
  });

  it('applies bounded jitter safely', () => {
    const low = computeBackoffMs(1, { jitterRatio: 0.2, random: () => 0 });
    const high = computeBackoffMs(1, { jitterRatio: 0.2, random: () => 1 });
    expect(low).toBe(800);
    expect(high).toBe(1200);
  });
});

describe('isHostStatusEvent', () => {
  it('validates concrete Option A host_status frames', () => {
    expect(
      isHostStatusEvent({
        type: 'host_status',
        status: 'online',
        domain: 'my-host',
        timestamp: '2026-12-27T20:00:00Z',
      }),
    ).toBe(true);

    expect(
      isHostStatusEvent({
        type: 'host_status',
        status: 'shutting_down',
        domain: 'my-host',
        timestamp: '2026-12-27T20:00:00Z',
      }),
    ).toBe(true);

    expect(isHostStatusEvent({ type: 'other', status: 'online' })).toBe(false);
    expect(isHostStatusEvent(null)).toBe(false);
  });
});
