import { beforeEach, describe, expect, it } from 'vitest';
import type { Manifest, ManifestAsset } from '@opensignage/contracts';
import { resolveAssetUrl } from './assets';
import { displayWsUrl, manifestSignature, nextBackoffMs, untilNextMinuteMs } from './connect';
import { clearToken, getOrCreateClientId, loadToken, saveToken } from './storage';

const mkAsset = (id: string, variant: ManifestAsset['variant'], sha256: string): ManifestAsset => ({
  id,
  revision: 1,
  kind: 'image',
  sha256,
  size: 100,
  mime: 'image/png',
  variant,
  url: `/device/v1/blobs/${sha256}`,
});

describe('display helpers', () => {
  beforeEach(() => {
    const store = new Map<string, string>();
    Object.defineProperty(window, 'localStorage', {
      configurable: true,
      value: {
        getItem: (k: string) => store.get(k) ?? null,
        setItem: (k: string, v: string) => void store.set(k, v),
        removeItem: (k: string) => void store.delete(k),
        clear: () => store.clear(),
      },
    });
  });

  it('resolves best asset variant with fallbacks', () => {
    const assets = [
      mkAsset('a1', 'orig', 'sha-orig'),
      mkAsset('a1', 'i1920', 'sha-1920'),
      mkAsset('a1', 'i512', 'sha-512'),
      mkAsset('a2', 'v720', 'sha-720'),
    ];
    expect(resolveAssetUrl(assets, 'a1', 'small')).toBe('/api/v1/display/blobs/sha-512');
    expect(resolveAssetUrl(assets, 'a1', 'display')).toBe('/api/v1/display/blobs/sha-1920');
    expect(resolveAssetUrl(assets, 'a2', 'display')).toBe('/api/v1/display/blobs/sha-720');
    expect(resolveAssetUrl(assets, 'missing', 'display')).toBeNull();
  });

  it('computes bounded exponential backoff with jitter', () => {
    expect(nextBackoffMs(0, () => 0)).toBe(1000);
    expect(nextBackoffMs(1, () => 0)).toBe(2000);
    expect(nextBackoffMs(10, () => 0)).toBe(15000);
    expect(nextBackoffMs(10, () => 0.99)).toBeLessThanOrEqual(15500);
  });

  it('schedules refresh right after next full minute', () => {
    expect(untilNextMinuteMs(60_000)).toBe(60_500);
    expect(untilNextMinuteMs(119_000)).toBe(1_500);
  });

  it('ignores manifest metadata when computing signature', () => {
    const base: Manifest = {
      id: 'd1',
      zoneId: 'z1',
      hash: 'h1',
      builtAt: '2026-01-01T00:00:00Z',
      minAgentVersion: '1.0',
      timezone: 'UTC',
      rules: [],
      playlists: [],
      presentations: [],
      products: { imageAssetIds: [] },
      assets: [],
      fonts: [],
    };
    const rebuilt: Manifest = { ...base, id: 'd2', hash: 'h2', builtAt: '2026-01-02T00:00:00Z' };
    expect(manifestSignature(base)).toBe(manifestSignature(rebuilt));
    expect(manifestSignature({ ...base, timezone: 'America/Toronto' })).not.toBe(manifestSignature(base));
  });

  it('builds ws/wss display URL cleanly', () => {
    expect(displayWsUrl({ protocol: 'https:', host: 'menu.example.com' }, 'tok')).toBe('wss://menu.example.com/api/v1/display/ws?token=tok');
    expect(displayWsUrl({ protocol: 'http:', host: 'localhost:8080' })).toBe('ws://localhost:8080/api/v1/display/ws');
  });

  it('persists and clears display token and client id', async () => {
    expect(await loadToken()).toBeNull();
    await saveToken('abc123');
    expect(await loadToken()).toBe('abc123');
    await clearToken();
    expect(await loadToken()).toBeNull();

    const cid1 = await getOrCreateClientId();
    const cid2 = await getOrCreateClientId();
    expect(cid1).toBe(cid2);
  });
});
