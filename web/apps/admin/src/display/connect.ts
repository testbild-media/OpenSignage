// Pure scheduling & connection resilience helpers for the browser display.
import type { Manifest } from '@opensignage/contracts';

/** Exponential backoff with bounded jitter (1s → 15s, retries forever). */
export function nextBackoffMs(attempt: number, rng: () => number = Math.random): number {
  const base = Math.min(15_000, 1_000 * 2 ** Math.max(0, Math.min(attempt, 6)));
  const jitter = Math.floor(rng() * 500);
  return Math.min(15_500, base + jitter);
}

/** Milliseconds until just after the next full minute of the server-corrected clock. */
export function untilNextMinuteMs(nowMs: number): number {
  return 60_000 - (nowMs % 60_000) + 500;
}

/** Signature that changes only when playable content changes (ignores build id/hash/time). */
export function manifestSignature(m: Manifest): string {
  const { id: _id, hash: _hash, builtAt: _built, ...rest } = m;
  return JSON.stringify(rest);
}

/** Same-origin WebSocket URL for the display live channel. */
export function displayWsUrl(loc: { protocol: string; host: string }, token?: string | null): string {
  const proto = loc.protocol === 'https:' ? 'wss' : 'ws';
  const base = `${proto}://${loc.host}/api/v1/display/ws`;
  return token ? `${base}?token=${encodeURIComponent(token)}` : base;
}
