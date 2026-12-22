import { describe, expect, it } from 'vitest';
import { connectionLabel, isWebPairingClaim, rotationLabel } from './WebDisplays';

const labels = { online: 'Online', onlineCount: 'Online · {count}', offline: 'Offline' };

describe('web display admin helpers', () => {
  it('formats connection label with multi-tab count', () => {
    expect(connectionLabel(false, 0, labels)).toBe('Offline');
    expect(connectionLabel(true, 1, labels)).toBe('Online');
    expect(connectionLabel(true, 3, labels)).toBe('Online · 3');
  });

  it('formats rotation labels', () => {
    expect(rotationLabel(0)).toBe('0°');
    expect(rotationLabel(90)).toBe('90°');
    expect(rotationLabel(270)).toBe('270°');
  });

  it('distinguishes auto-detected web_display claim responses from devices', () => {
    expect(isWebPairingClaim({ kind: 'web_display', webDisplay: { id: 'wd1' } })).toBe(true);
    expect(isWebPairingClaim({ id: 'dev1', name: 'Pi 4' })).toBe(false);
    expect(isWebPairingClaim(null)).toBe(false);
  });
});
