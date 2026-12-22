# Browser-Only Web Displays

OpenSignage supports **browser-only TV displays** (`/display`) alongside dedicated Raspberry Pi / Linux agent players (`opensignage-agent`). Any smart TV, tablet, or desktop browser can display a live, fullscreen menu board without installing a player agent. Existing agent players continue to work unchanged.

## Architecture Overview

- **`internal/server/db/migrations/0020_web_displays.sql`** — Dedicated `web_displays` and `web_display_pairings` tables, isolated from agent `devices`, `pairing_requests`, update rollouts, and hardware alerts.
- **`internal/server/zoneeval`** — Shared manifest, live-state, and schedule evaluation helper used by both the admin Zone Preview and browser Web Displays so playback always matches agent players.
- **`internal/server/webdisplays`** — Self-contained module registered via `app.Register` that plugs into `devices` through `devices.ExtraPairingProvider` (the same hook pattern used by `updates`).

## Unified PIN Auto-Detection

There is no manual "Player vs Web" chooser when claiming a screen:

- Both `pairing_requests` (Pi/Linux agent) and `web_display_pairings` (browser TV) enforce **global 6-digit PIN uniqueness** inside a single SQLite write transaction.
- `GET /api/v1/devices/pairing` returns both types merged, each marked with `kind: "device"` or `kind: "web_display"`.
- `POST /api/v1/devices/claim` checks both tables automatically and claims whichever screen matches the PIN.
- `DELETE /api/v1/devices/pairing/{id}` dismisses either type.

## API Contracts

### Admin API (session + CSRF + role checks)

| Endpoint | Role | Description |
| :--- | :--- | :--- |
| `GET /api/v1/web-displays` | `RoleUser` | List web displays with `online`, `connections`, `lastSeenAt` |
| `POST /api/v1/web-displays` | `RoleOperator` | Create a direct-link web display; returns `{ webDisplay, token, url }` once |
| `PATCH /api/v1/web-displays/{id}` | `RoleOperator` (`Scoped`) | Update `name`, `zoneId`, `groupId`, `position`, `scaleMode`, `rotation`, `blackout` |
| `POST /api/v1/web-displays/{id}/rotate-token` | `RoleOperator` | Invalidate old token, close WS with `4001`, return new `{ webDisplay, token, url }` |
| `POST /api/v1/web-displays/{id}/reload` | `RoleOperator` (`Scoped`) | Send `{"topic":"cmd","kind":"reload"}` over WS |
| `DELETE /api/v1/web-displays/{id}` | `RoleOperator` | Delete display and close WS with `4001` |

### Browser Display API (rate-limited pairing or display-token auth)

| Endpoint | Auth | Description |
| :--- | :--- | :--- |
| `POST /api/v1/display/pair/request` | Rate-limited (`ipLimiter`) | Request/refresh a 6-digit PIN (reused per `clientId`, max 5/IP, max 500 global) |
| `GET /api/v1/display/pair/status?id=&secret=` | `secret_hash` | Poll pairing state; returns plaintext `token` **exactly once** when claimed |
| `POST /api/v1/display/session` | Bearer / body / query token | Validates token and sets 1-year `HttpOnly; SameSite=Lax` cookie `os_display` |
| `GET /api/v1/display/state` | Cookie / Bearer / `?token=` | Evaluates zone via `zoneeval`, caches zone blob SHAs, returns full snapshot |
| `GET /api/v1/display/ws` | Cookie / Bearer / `?token=` | Multi-tab-safe live WS (`hello` with `serverTime`, `live`, `content`, `zones`, `products`, `display`, `cmd/reload`, `resync`), 20s ping, closes `4001` on revoke |
| `GET /api/v1/display/blobs/{sha256}` | Cookie / Bearer / `?token=` | Range-capable immutable blob server (media + custom fonts), strictly scoped to the display's zone |

## Browser Display (`/display`)

Open `https://<server>/display` on any smart TV, tablet, or desktop browser:

- **URL options:**
  - `/display` — clean URL (shows a 6-digit PIN until claimed in **Devices**).
  - `/display?token=<secret>` — direct-link pairing (token is saved locally and exchanged for a 1-year `HttpOnly` cookie).
  - `?audio=1` — allow unmuted video playback (videos start muted by default to comply with smart TV autoplay rules).
- **Persistence & resilience:**
  - Stores the display token in `localStorage`, `IndexedDB` (backup), and a 1-year `HttpOnly; SameSite=Lax` cookie (`os_display`).
  - Caches the last rendered zone snapshot in `localStorage` + `IndexedDB` so reloads during a brief outage keep displaying the menu.
  - Never logs itself out on network drops, 5xx errors, or server restarts (`1001`). Only an explicit `401` or WS `4001` (token rotated or display deleted) clears credentials and returns to the PIN pairing screen.
  - WebSocket reconnects forever with exponential backoff + jitter (`1s → 15s`), a 45s client watchdog, 45s HTTP fallback polling when WS is blocked, and a minute-boundary timer for exact daypart schedule transitions.
- **TV ergonomics:** fullscreen `100vw × 100vh`, hidden cursor, CSS rotation (`0°/90°/180°/270°`), Screen Wake Lock API, and a fading fullscreen button on touch/pointer devices.

## Admin UI (`Devices`)

- **Unified pairing:** Pending Raspberry Pi players and browser displays appear in the same list, badged **Player** or **Web**. Click **Pair by PIN** (or a row's **Take over** button) and enter the 6-digit PIN — the server detects the screen type automatically.
- **Web displays section:** Shows live status (`Online`, `Online · N` for multiple tabs/TVs, or `Offline`), assigned zone/group/place, scale mode, rotation, blackout badge, and quick actions (reload, blackout, edit, rotate link, delete).
- **Direct link:** Click **Create web link** to generate a ready-to-open `/display?token=<secret>` URL without PIN pairing (shown once with copy and open buttons).

## Security & Reverse Proxy Notes

- Display tokens are 256-bit random values stored only as SHA-256 hashes (`token_hash`) and compared in constant time (`secret_hash`).
- Display tokens never grant access to admin `/api/v1/*` routes.
- Cross-zone blob requests return `404`.
- When running behind a reverse proxy (Caddy, Nginx, etc.) with a trusted TLS certificate, set `OS_TRUST_PROXY=1` so pairing rate limits and `Secure` cookie detection honor `X-Forwarded-For` / `X-Forwarded-Proto`.
