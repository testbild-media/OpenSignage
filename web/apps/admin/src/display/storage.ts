// Triple-tier credential persistence (localStorage + IndexedDB backup) and offline
// snapshot caching so smart TV browsers stay paired across crashes, reloads and outages.

const TOKEN_KEY = 'os_display_token';
const CLIENT_ID_KEY = 'os_display_client_id';
const STATE_CACHE_KEY = 'os_display_last_state';
const IDB_NAME = 'opensignage_display';
const IDB_STORE = 'kv';

function openIDB(): Promise<IDBDatabase | null> {
  if (typeof indexedDB === 'undefined') return Promise.resolve(null);
  return new Promise((resolve) => {
    try {
      const req = indexedDB.open(IDB_NAME, 1);
      req.onupgradeneeded = () => {
        if (!req.result.objectStoreNames.contains(IDB_STORE)) {
          req.result.createObjectStore(IDB_STORE);
        }
      };
      req.onsuccess = () => resolve(req.result);
      req.onerror = () => resolve(null);
    } catch {
      resolve(null);
    }
  });
}

async function idbGet(key: string): Promise<string | null> {
  const db = await openIDB();
  if (!db) return null;
  return new Promise((resolve) => {
    try {
      const tx = db.transaction(IDB_STORE, 'readonly');
      const req = tx.objectStore(IDB_STORE).get(key);
      req.onsuccess = () => resolve(typeof req.result === 'string' ? req.result : null);
      req.onerror = () => resolve(null);
    } catch {
      resolve(null);
    }
  });
}

async function idbSet(key: string, val: string): Promise<void> {
  const db = await openIDB();
  if (!db) return;
  return new Promise((resolve) => {
    try {
      const tx = db.transaction(IDB_STORE, 'readwrite');
      tx.objectStore(IDB_STORE).put(val, key);
      tx.oncomplete = () => resolve();
      tx.onerror = () => resolve();
    } catch {
      resolve();
    }
  });
}

async function idbDel(key: string): Promise<void> {
  const db = await openIDB();
  if (!db) return;
  return new Promise((resolve) => {
    try {
      const tx = db.transaction(IDB_STORE, 'readwrite');
      tx.objectStore(IDB_STORE).delete(key);
      tx.oncomplete = () => resolve();
      tx.onerror = () => resolve();
    } catch {
      resolve();
    }
  });
}

function lsGet(key: string): string | null {
  try {
    return window.localStorage.getItem(key);
  } catch {
    return null;
  }
}

function lsSet(key: string, val: string): void {
  try {
    window.localStorage.setItem(key, val);
  } catch {
    // Storage quota or private mode: IndexedDB/cookie still hold it.
  }
}

function lsDel(key: string): void {
  try {
    window.localStorage.removeItem(key);
  } catch {
    // ignore
  }
}

export async function saveToken(token: string): Promise<void> {
  lsSet(TOKEN_KEY, token);
  await idbSet(TOKEN_KEY, token);
}

export async function loadToken(): Promise<string | null> {
  const fromLS = lsGet(TOKEN_KEY);
  if (fromLS) {
    // Keep IndexedDB backup in sync.
    void idbSet(TOKEN_KEY, fromLS);
    return fromLS;
  }
  const fromIDB = await idbGet(TOKEN_KEY);
  if (fromIDB) {
    lsSet(TOKEN_KEY, fromIDB);
    return fromIDB;
  }
  return null;
}

export async function clearToken(): Promise<void> {
  lsDel(TOKEN_KEY);
  await idbDel(TOKEN_KEY);
}

export async function getOrCreateClientId(): Promise<string> {
  const existing = lsGet(CLIENT_ID_KEY) ?? (await idbGet(CLIENT_ID_KEY));
  if (existing) {
    lsSet(CLIENT_ID_KEY, existing);
    return existing;
  }
  const raw =
    typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function'
      ? `web-${crypto.randomUUID()}`
      : `web-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 12)}`;
  lsSet(CLIENT_ID_KEY, raw);
  await idbSet(CLIENT_ID_KEY, raw);
  return raw;
}

export async function cacheState(rawJson: string): Promise<void> {
  lsSet(STATE_CACHE_KEY, rawJson);
  await idbSet(STATE_CACHE_KEY, rawJson);
}

export async function loadCachedState(): Promise<string | null> {
  const fromLS = lsGet(STATE_CACHE_KEY);
  if (fromLS) return fromLS;
  return idbGet(STATE_CACHE_KEY);
}

export async function clearCachedState(): Promise<void> {
  lsDel(STATE_CACHE_KEY);
  await idbDel(STATE_CACHE_KEY);
}
