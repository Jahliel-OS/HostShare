import type {
  CatalogUpdatedEvent,
  ConnectionStatus,
  HostStatusEvent,
  SessionRevokedEvent,
} from './types';

export interface BackoffOptions {
  baseMs?: number;
  maxMs?: number;
  jitterRatio?: number;
  random?: () => number;
}

/**
 * Computes exponential reconnect delay (e.g. 500ms -> 1s -> 2s -> 4s -> 8s -> 15s cap).
 */
export function computeBackoffMs(attempt: number, opts: BackoffOptions = {}): number {
  const baseMs = opts.baseMs ?? 500;
  const maxMs = opts.maxMs ?? 15_000;
  const jitterRatio = opts.jitterRatio ?? 0.2;
  const rand = opts.random ?? Math.random;

  const safeAttempt = Math.max(0, Math.floor(attempt));
  const exp = Math.min(maxMs, baseMs * Math.pow(2, safeAttempt));
  if (jitterRatio <= 0) {
    return Math.round(exp);
  }
  const jitter = exp * jitterRatio * (rand() * 2 - 1);
  return Math.max(100, Math.round(Math.min(maxMs, exp + jitter)));
}

export function isHostStatusEvent(value: unknown): value is HostStatusEvent {
  if (typeof value !== 'object' || value === null) {
    return false;
  }
  const obj = value as Record<string, unknown>;
  return (
    obj['type'] === 'host_status' &&
    (obj['status'] === 'online' || obj['status'] === 'shutting_down') &&
    typeof obj['domain'] === 'string' &&
    typeof obj['timestamp'] === 'string'
  );
}

export function isCatalogUpdatedEvent(value: unknown): value is CatalogUpdatedEvent {
  if (typeof value !== 'object' || value === null) {
    return false;
  }
  const obj = value as Record<string, unknown>;
  return (
    obj['type'] === 'catalog_updated' &&
    typeof obj['domain'] === 'string' &&
    typeof obj['timestamp'] === 'string'
  );
}

export function isSessionRevokedEvent(value: unknown): value is SessionRevokedEvent {
  if (typeof value !== 'object' || value === null) {
    return false;
  }
  const obj = value as Record<string, unknown>;
  return obj['type'] === 'session_revoked' && typeof obj['reason'] === 'string';
}

export interface HostStatusUpdate {
  connection: ConnectionStatus;
  domain?: string;
  lastHeartbeat?: string;
  retryAttempt: number;
  nextRetryMs: number | null;
}

export class HostStatusClient {
  private ws: WebSocket | null = null;
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null;
  private attempt = 0;
  private disposed = false;
  private readonly url: string;
  private readonly onUpdate: (update: HostStatusUpdate) => void;
  private readonly onCatalogUpdated?: () => void;
  private readonly onSessionRevoked?: () => void;

  constructor(
    url: string,
    onUpdate: (update: HostStatusUpdate) => void,
    onCatalogUpdated?: () => void,
    onSessionRevoked?: () => void,
  ) {
    this.url = url;
    this.onUpdate = onUpdate;
    this.onCatalogUpdated = onCatalogUpdated;
    this.onSessionRevoked = onSessionRevoked;
  }

  start(): void {
    this.disposed = false;
    this.connect();
  }

  stop(): void {
    this.disposed = true;
    if (this.reconnectTimer !== null) {
      clearTimeout(this.reconnectTimer);
      this.reconnectTimer = null;
    }
    if (this.ws !== null) {
      this.ws.onopen = null;
      this.ws.onmessage = null;
      this.ws.onerror = null;
      this.ws.onclose = null;
      try {
        this.ws.close(1000, 'client unmount');
      } catch {
        // Ignore close errors during teardown.
      }
      this.ws = null;
    }
  }

  private connect(): void {
    if (this.disposed) {
      return;
    }
    try {
      const ws = new WebSocket(this.url);
      this.ws = ws;

      ws.onmessage = (ev: MessageEvent<unknown>) => {
        if (typeof ev.data !== 'string') {
          return;
        }
        let parsed: unknown;
        try {
          parsed = JSON.parse(ev.data);
        } catch {
          return;
        }
        if (isSessionRevokedEvent(parsed)) {
          this.stop();
          this.onSessionRevoked?.();
          return;
        }
        if (isCatalogUpdatedEvent(parsed)) {
          this.onCatalogUpdated?.();
          return;
        }
        if (!isHostStatusEvent(parsed)) {
          return;
        }
        if (parsed.status === 'online') {
          this.attempt = 0;
          this.onUpdate({
            connection: 'online',
            domain: parsed.domain,
            lastHeartbeat: parsed.timestamp,
            retryAttempt: 0,
            nextRetryMs: null,
          });
        } else {
          this.onUpdate({
            connection: 'offline',
            domain: parsed.domain,
            lastHeartbeat: parsed.timestamp,
            retryAttempt: this.attempt,
            nextRetryMs: null,
          });
        }
      };

      ws.onerror = () => {
        // Close handler manages reconnect scheduling.
      };

      ws.onclose = (ev: CloseEvent) => {
        this.ws = null;
        if (this.disposed) {
          return;
        }
        if (ev.code === 1008) {
          this.stop();
          this.onSessionRevoked?.();
          return;
        }
        const delayMs = computeBackoffMs(this.attempt);
        this.attempt += 1;
        this.onUpdate({
          connection: 'offline',
          retryAttempt: this.attempt,
          nextRetryMs: delayMs,
        });
        this.reconnectTimer = setTimeout(() => {
          this.reconnectTimer = null;
          this.connect();
        }, delayMs);
      };
    } catch {
      const delayMs = computeBackoffMs(this.attempt);
      this.attempt += 1;
      this.onUpdate({
        connection: 'offline',
        retryAttempt: this.attempt,
        nextRetryMs: delayMs,
      });
      this.reconnectTimer = setTimeout(() => {
        this.reconnectTimer = null;
        this.connect();
      }, delayMs);
    }
  }
}

export function defaultWebSocketUrl(): string {
  const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
  return `${proto}//${window.location.host}/api/v1/ws`;
}
