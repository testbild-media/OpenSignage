// Browser-only OpenSignage TV display (/display).
// Reuses @opensignage/render directly — no agent box required.
import './display.css';
import logoUrl from '../../../../../branding/logo_horizontal.svg';
import type { FontManifest, LiveState, Manifest, Money, Presentation, ScaleMode, ScheduleTicker, Slide, Typography } from '@opensignage/contracts';
import {
  LiveStore,
  Sequencer,
  Stage,
  ZoneTickerOverlay,
  contentFromManifest,
  customFontCss,
  fontFaceCss,
  installStyle,
  zoneTickerSuppressed,
  type RenderEnv,
} from '@opensignage/render';
import { createDisplayAssets } from './assets';
import { displayWsUrl, manifestSignature, nextBackoffMs, untilNextMinuteMs } from './connect';
import { cacheState, clearCachedState, clearToken, getOrCreateClientId, loadCachedState, loadToken, saveToken } from './storage';
import { restrictNamespaces, setLanguage, t } from '@opensignage/i18n';

restrictNamespaces(['common', 'player']);

interface DisplayMeta {
  id: string;
  name: string;
  zoneId?: string;
  zoneName?: string;
  groupId?: string;
  position: number;
  scaleMode: ScaleMode;
  rotation: 0 | 90 | 180 | 270;
  blackout: boolean;
}

interface DisplayStatePayload {
  display: DisplayMeta;
  zoneState?: 'OPEN' | 'CLOSED';
  timezone: string;
  serverTime: string;
  noZone?: boolean;
  manifest?: Manifest;
  live?: LiveState;
  prices?: Record<string, Money>;
  ticker?: ScheduleTicker | null;
  images?: Record<string, string>;
  screen?: {
    kind: 'closed' | 'rule' | 'cleared';
    playlistId?: string;
    ruleId?: string;
    since?: string;
    position: number;
    items?: string[] | null;
  };
}

const $ = <T extends HTMLElement = HTMLElement>(id: string): T => document.getElementById(id) as T;

const params = new URLSearchParams(window.location.search);
const urlToken = params.get('token')?.trim() || '';
const allowAudio = params.get('audio') === '1';

const stageWrap = $('stage-wrap');
const stageEl = $('stage');
const tickerEl = $('zone-ticker');
const blackEl = $('black');
const screenEl = $('screen');
const fsBtn = $<HTMLButtonElement>('fs-btn');

const live = new LiveStore();
const stage = new Stage(stageEl, 'contain');
const overlay = new ZoneTickerOverlay(tickerEl);
let currentSlide: Slide | null = null;
let currentScale: ScaleMode = 'contain';
let currentManifest: Manifest | null = null;
let currentSig = '';
let currentToken: string | null = null;
let assets = createDisplayAssets(null);
let ws: WebSocket | null = null;
let wsAttempt = 0;
let wsWatchdog = 0;
let wsRetryTimer = 0;
let pollTimer = 0;
let minuteTimer = 0;
let pairTimer = 0;
let wakeLock: WakeLockSentinel | null = null;
let playing = false;

const updateTicker = (): void => {
  const show = playing && !zoneTickerSuppressed(currentSlide);
  overlay.update(show ? live.ticker : null, window.innerHeight / 1080 || 0.5);
};

const seq = buildSequencer();

function buildSequencer(): Sequencer {
  return new Sequencer(
    stage,
    (p: Presentation | null): RenderEnv => ({
      typography: p?.typography ?? (currentManifest?.presentations[0]?.typography as Typography),
      assets,
      live,
      mode: 'play',
    }),
    {
      onSlide(slide) {
        currentSlide = slide;
        updateTicker();
      },
      now: () => live.now().getTime(),
    },
  );
}

// Keep videos muted by default so Smart TV browsers never block autoplay.
if (!allowAudio) {
  const mute = (e: Event): void => {
    const m = e.target as HTMLMediaElement;
    if (m && !m.muted) m.muted = true;
  };
  for (const ev of ['loadstart', 'play', 'volumechange']) {
    stageEl.addEventListener(ev, mute, true);
  }
}

// ---------------------------------------------------------------- overlays

function escapeHtml(s: string): string {
  return s.replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c]!);
}

function showOverlay(html: string): void {
  playing = false;
  updateTicker();
  screenEl.innerHTML = html;
  screenEl.classList.remove('hidden');
}

function hideOverlay(): void {
  screenEl.classList.add('hidden');
}

function showPairingPin(pin: string): void {
  const boxes = [...pin].map((d) => `<span>${escapeHtml(d)}</span>`).join('');
  showOverlay(
    `<img class="logo" src="${logoUrl}" alt="OpenSignage">
     <h1>${escapeHtml(t('player.pairing.title'))}</h1>
     <div class="pin">${boxes}</div>
     <p>${escapeHtml(t('player.pairing.hint'))}</p>
     <div class="meta">${escapeHtml(location.origin)}</div>`,
  );
}

function showStandby(title: string, hint: string, name?: string): void {
  showOverlay(
    `<img class="logo" src="${logoUrl}" alt="OpenSignage">
     <h1>${escapeHtml(title)}</h1>
     <p>${escapeHtml(hint)}</p>
     ${name ? `<div class="meta"><b>${escapeHtml(name)}</b></div>` : ''}`,
  );
}

function showLoading(): void {
  showOverlay(`<img class="logo" src="${logoUrl}" alt="OpenSignage"><div class="spinner"></div><p>${escapeHtml(t('player.web.connecting'))}</p>`);
}

// ---------------------------------------------------------------- wake lock & fullscreen

async function acquireWakeLock(): Promise<void> {
  try {
    if ('wakeLock' in navigator && document.visibilityState === 'visible') {
      wakeLock = await navigator.wakeLock.request('screen');
      wakeLock.addEventListener('release', () => {
        wakeLock = null;
      });
    }
  } catch {
    // Unsupported or denied — safe to ignore.
  }
}

document.addEventListener('visibilitychange', () => {
  if (document.visibilityState === 'visible') {
    void acquireWakeLock();
    if (currentToken) void fetchState();
  }
});

let fsHideTimer = 0;
function revealFsButton(): void {
  if (!document.fullscreenEnabled || document.fullscreenElement) return;
  fsBtn.classList.remove('hidden');
  window.clearTimeout(fsHideTimer);
  fsHideTimer = window.setTimeout(() => fsBtn.classList.add('hidden'), 5_000);
}
fsBtn.addEventListener('click', () => {
  void document.documentElement.requestFullscreen?.().catch(() => {});
  fsBtn.classList.add('hidden');
});
window.addEventListener('pointermove', revealFsButton, { passive: true });
window.addEventListener('touchstart', revealFsButton, { passive: true });
window.addEventListener('resize', updateTicker);

// ---------------------------------------------------------------- state rendering

function applyRotation(rot: number): void {
  stageWrap.classList.remove('rot-90', 'rot-180', 'rot-270');
  if (rot === 90 || rot === 180 || rot === 270) stageWrap.classList.add(`rot-${rot}`);
}

function applyScaleMode(mode: ScaleMode): void {
  if (mode === currentScale) return;
  currentScale = mode;
  stage.setScaleMode(mode);
}

function applyState(data: DisplayStatePayload): void {
  const { display } = data;
  applyRotation(display.rotation);
  applyScaleMode(display.scaleMode);
  blackEl.classList.toggle('hidden', !display.blackout);

  if (data.serverTime) {
    const serverMs = Date.parse(data.serverTime);
    if (Number.isFinite(serverMs)) {
      live.setClock(serverMs - Date.now(), data.timezone || 'UTC');
    }
  }

  if (data.noZone || !data.manifest || !data.live) {
    seq.play(null);
    showStandby(t('player.standby.title'), t('player.standby.hint'), display.name);
    return;
  }

  const sig = manifestSignature(data.manifest);
  if (sig !== currentSig) {
    currentSig = sig;
    currentManifest = data.manifest;
    assets = createDisplayAssets(data.manifest);
    installStyle('os-custom-fonts', customFontCss(data.manifest.fonts ?? [], (f) => `/api/v1/display/blobs/${f.sha256}`));
    seq.setContent(contentFromManifest(data.manifest));
  }

  live.set(data.live, data.prices ?? {}, data.ticker ?? null, data.images ?? {});

  const sc = data.screen;
  if (!sc || !sc.playlistId || sc.kind === 'cleared') {
    seq.play(null);
    showStandby(t('player.web.noPlaylistTitle'), t('player.web.noPlaylistHint'), display.name);
    return;
  }

  hideOverlay();
  playing = true;
  const anchor = sc.since ? Date.parse(sc.since) : null;
  seq.play(sc.playlistId, Number.isFinite(anchor) ? anchor : null, sc.position || display.position || 1, sc.items ?? null);
  updateTicker();
  scheduleNextMinute();
}

function scheduleNextMinute(): void {
  window.clearTimeout(minuteTimer);
  minuteTimer = window.setTimeout(() => {
    if (currentToken) void fetchState();
    scheduleNextMinute();
  }, untilNextMinuteMs(live.now().getTime()));
}

// ---------------------------------------------------------------- network & auth

function authHeaders(token: string | null): HeadersInit {
  return token ? { Authorization: `Bearer ${token}` } : {};
}

async function mintSessionCookie(token: string): Promise<'ok' | 'revoked' | 'error'> {
  try {
    const res = await fetch('/api/v1/display/session', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      credentials: 'same-origin',
      body: JSON.stringify({ token }),
    });
    if (res.status === 401) return 'revoked';
    return res.ok ? 'ok' : 'error';
  } catch {
    return 'error';
  }
}

async function handleRevoked(): Promise<void> {
  stopRealtime();
  currentToken = null;
  currentSig = '';
  currentManifest = null;
  seq.play(null);
  await clearToken();
  await clearCachedState();
  void startPairing();
}

async function fetchState(): Promise<void> {
  try {
    const res = await fetch('/api/v1/display/state', {
      headers: authHeaders(currentToken),
      credentials: 'same-origin',
      cache: 'no-store',
    });
    if (res.status === 401) {
      await handleRevoked();
      return;
    }
    if (!res.ok) return; // Transient 5xx: keep showing cached content!
    const raw = await res.text();
    const data = JSON.parse(raw) as DisplayStatePayload;
    void cacheState(raw);
    applyState(data);
  } catch {
    // Offline: keep showing last good state.
  }
}

function stopRealtime(): void {
  window.clearTimeout(wsRetryTimer);
  window.clearTimeout(wsWatchdog);
  window.clearInterval(pollTimer);
  pollTimer = 0;
  window.clearTimeout(minuteTimer);
  if (ws) {
    const old = ws;
    ws = null;
    old.onclose = null;
    old.onmessage = null;
    old.close();
  }
}

function startFallbackPoll(): void {
  if (pollTimer) return;
  pollTimer = window.setInterval(() => {
    void fetchState();
  }, 45_000);
}

function stopFallbackPoll(): void {
  if (pollTimer) {
    window.clearInterval(pollTimer);
    pollTimer = 0;
  }
}

function resetWatchdog(): void {
  window.clearTimeout(wsWatchdog);
  wsWatchdog = window.setTimeout(() => {
    // Zombie socket (no traffic/ping for 45s) — force reconnect.
    ws?.close();
  }, 45_000);
}

function connectWS(): void {
  if (!currentToken && !document.cookie.includes('os_display=')) return;
  window.clearTimeout(wsRetryTimer);
  const socket = new WebSocket(displayWsUrl(window.location, currentToken));
  ws = socket;
  resetWatchdog();

  socket.onopen = () => {
    if (ws !== socket) return;
    wsAttempt = 0;
    stopFallbackPoll();
    resetWatchdog();
    void fetchState();
  };

  socket.onmessage = (ev) => {
    if (ws !== socket) return;
    resetWatchdog();
    try {
      const msg = JSON.parse(String(ev.data)) as { topic?: string; kind?: string; serverTime?: string };
      if (msg.topic === 'hello' && msg.serverTime) {
        const serverMs = Date.parse(msg.serverTime);
        if (Number.isFinite(serverMs)) live.setClock(serverMs - Date.now(), live.timezone);
        return;
      }
      if (msg.topic === 'cmd' && msg.kind === 'reload') {
        location.reload();
        return;
      }
      if (msg.topic) void fetchState();
    } catch {
      // ignore malformed notification
    }
  };

  socket.onclose = (ev) => {
    if (ws !== socket) return;
    ws = null;
    window.clearTimeout(wsWatchdog);
    if (ev.code === 4001) {
      void handleRevoked();
      return;
    }
    startFallbackPoll();
    const delay = nextBackoffMs(wsAttempt++);
    wsRetryTimer = window.setTimeout(connectWS, delay);
  };
}

// ---------------------------------------------------------------- PIN pairing

async function startPairing(): Promise<void> {
  window.clearTimeout(pairTimer);
  showLoading();
  const clientId = await getOrCreateClientId();
  try {
    const res = await fetch('/api/v1/display/pair/request', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ clientId, userAgent: navigator.userAgent }),
    });
    if (!res.ok) {
      pairTimer = window.setTimeout(() => void startPairing(), 5_000);
      return;
    }
    const pr = (await res.json()) as { pairingId: string; pin: string; secret: string };
    showPairingPin(pr.pin);

    const poll = async (): Promise<void> => {
      try {
        const stRes = await fetch(
          `/api/v1/display/pair/status?id=${encodeURIComponent(pr.pairingId)}&secret=${encodeURIComponent(pr.secret)}`,
          { cache: 'no-store' },
        );
        if (!stRes.ok) {
          pairTimer = window.setTimeout(() => void poll(), 3_000);
          return;
        }
        const st = (await stRes.json()) as { state: 'pending' | 'claimed' | 'expired'; token?: string };
        if (st.state === 'expired') {
          void startPairing();
          return;
        }
        if (st.state === 'claimed' && st.token) {
          await saveToken(st.token);
          currentToken = st.token;
          await mintSessionCookie(st.token);
          await fetchState();
          connectWS();
          return;
        }
      } catch {
        // Retry on network glitch.
      }
      pairTimer = window.setTimeout(() => void poll(), 2_000);
    };
    pairTimer = window.setTimeout(() => void poll(), 2_000);
  } catch {
    showStandby(t('player.web.serverConnecting'), t('player.web.serverWaiting'));
    pairTimer = window.setTimeout(() => void startPairing(), 5_000);
  }
}

// ---------------------------------------------------------------- boot

async function loadBundledFonts(): Promise<void> {
  try {
    const res = await fetch('/fonts/bundled/manifest.json', { cache: 'no-cache' });
    if (res.ok) {
      installStyle('os-fonts', fontFaceCss((await res.json()) as FontManifest, '/fonts/bundled'));
    }
  } catch {
    // Offline: fallback fonts stay active.
  }
}

async function boot(): Promise<void> {
  const navLang = (navigator.language || 'en').slice(0, 2).toLowerCase();
  await setLanguage(navLang).catch(() => setLanguage('en'));
  void loadBundledFonts();
  void acquireWakeLock();
  showLoading();

  // Render cached snapshot immediately if available (survives reload with no Wi-Fi).
  const cached = await loadCachedState();
  if (cached) {
    try {
      applyState(JSON.parse(cached) as DisplayStatePayload);
    } catch {
      // ignore corrupted cache
    }
  }

  if (urlToken) {
    const session = await mintSessionCookie(urlToken);
    if (session === 'revoked') {
      await handleRevoked();
      return;
    }
    await saveToken(urlToken);
    currentToken = urlToken;
    await fetchState();
    connectWS();
    return;
  }

  const stored = await loadToken();
  if (stored) {
    const session = await mintSessionCookie(stored);
    if (session === 'revoked') {
      await handleRevoked();
      return;
    }
    currentToken = stored;
    await fetchState();
    connectWS();
    return;
  }

  // Fallback: check if an existing HttpOnly cookie is still valid.
  try {
    const probe = await fetch('/api/v1/display/state', { credentials: 'same-origin', cache: 'no-store' });
    if (probe.ok) {
      const raw = await probe.text();
      void cacheState(raw);
      applyState(JSON.parse(raw) as DisplayStatePayload);
      connectWS();
      return;
    }
  } catch {
    if (cached) {
      // Stay on cached menu while offline.
      pollTimer = window.setInterval(() => void fetchState(), 15_000);
      return;
    }
  }

  void startPairing();
}

void boot();
