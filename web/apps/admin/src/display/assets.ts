// Resolves manifest asset IDs to content-addressed, zone-scoped display blob URLs.
import type { Manifest, ManifestAsset } from '@opensignage/contracts';
import type { AssetResolver } from '@opensignage/render';

export type AssetPurpose = Parameters<AssetResolver['url']>[1];

const PREFERENCE: Record<string, string[]> = {
  small: ['i512', 'i1920', 'orig'],
  poster: ['poster', 'i512', 'i1920', 'orig'],
  display: ['i1920', 'v1080h', 'v1080', 'v720', 'orig'],
  audio: ['a', 'orig'],
};

export function resolveAssetUrl(assets: ManifestAsset[], id: string, purpose: AssetPurpose): string | null {
  if (!id) return null;
  const candidates = assets.filter((a) => a.id === id);
  if (candidates.length === 0) return null;
  const byVariant = new Map(candidates.map((a) => [a.variant, a]));
  const chain = PREFERENCE[purpose] ?? [purpose, 'orig'];
  for (const v of chain) {
    const hit = byVariant.get(v);
    if (hit?.sha256) return `/api/v1/display/blobs/${hit.sha256}`;
  }
  const fallback = candidates.find((a) => a.variant !== 'poster' && a.sha256) ?? candidates[0];
  return fallback?.sha256 ? `/api/v1/display/blobs/${fallback.sha256}` : null;
}

export function createDisplayAssets(manifest: Manifest | null): AssetResolver {
  const list = manifest?.assets ?? [];
  return {
    url(id, purpose) {
      return resolveAssetUrl(list, id, purpose);
    },
  };
}
