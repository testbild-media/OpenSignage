# OpenSignage – Architecture

How OpenSignage is built: components, ports, data flows, the contracts between server,
agent and player, storage and the server modules. Keep this file in sync with the code
(same commit). What the software does is described in the [README](README.md), how to
install and use it in [docs/](docs/README.md).

## 1. Components

```
                 ┌──────────────────────── Server (Go, one binary) ──────────────────────────┐
 Browser ──443──►│ web: admin SPA, /control, admin API /api/v1, admin WS /api/v1/ws        │
 (Admin/Tablet)  │ core: auth · users · audit · settings · media · content · products ·     │
                 │       zones · schedules · deploy builder · live hub · devices · updates  │
 Player ─7443───►│ device API /device/v1 (+ WS), pinned identity cert                       │
 Player ─7444/udp│ discovery responder                                                       │
                 │ SQLite (WAL) + blobs/ + fonts/ + backups/                                 │
                 └───────────────────────────────────────────────────────────────────────────┘

 ┌──────────── Client device ────────────────────────────────────────────────────────────┐
 │ opensignage-agent (Go, systemd)                                                       │
 │   ├─ server link: discovery, pairing, WS (live/actions), sync (HTTPS, Range)          │
 │   ├─ local state: JSON files (atomic), blob cache                                     │
 │   ├─ scheduler: evaluates time schedules locally (shared Go package)                  │
 │   ├─ loopback server 127.0.0.1:7600 → player app, assets, fonts, WS to player         │
 │   ├─ client WebGUI :8443 (HTTPS, server-rendered HTML)                                │
 │   │    └─ network settings: root helper opensignage-netctl via sudo (fixed commands)  │
 │   ├─ kiosk supervisor: Chromium child process, CDP, watchdog with backoff             │
 │   ├─ display provider (X11/xrandr; a fake one for tests)                              │
 │   └─ updater (install side by side, health check, self rollback)                      │
 │ opensignage-display.service: Xorg + xinit (no desktop), logind session on tty7        │
 │ Chromium kiosk → http://127.0.0.1:7600/ (player app = @opensignage/render)            │
 └───────────────────────────────────────────────────────────────────────────────────────┘
```

Repository layout:

| Path | Content |
| --- | --- |
| `cmd/opensignage-server`, `cmd/opensignage-agent` | binaries |
| `cmd/opensignage-netctl` | root helper of the network settings on players (§6.1) |
| `cmd/osrelease` | release tool (build matrix, pack, sign, verify, keygen) |
| `internal/contracts` | Go contract types (source of truth) + validation |
| `internal/schedule` | time schedule evaluation (server and agent) |
| `internal/server/...` | server modules |
| `internal/agent/...` | agent modules |
| `internal/common/...` | logging, atomic files, tls, discovery, i18n, version |
| `web/` | npm workspace: `packages/contracts`, `packages/render`, `packages/i18n`, `packages/ui`, `apps/admin` (admin + editor + control), `apps/player` |
| `locales/<lang>/<ns>.json` | translations, read by Go and TS |
| `fonts/` | bundled fonts (woff2), `manifest.json`, licenses |
| `branding/` | logos |
| `installer/` | Linux server/client installers + uninstallers, systemd units |
| `testdata/contracts/` | JSON fixtures validated by Go and TS tests |
| `tools/` | font bundle builder, translation checks, license checks |
| `scripts/` | build and release helpers |
| `docs/` | installation, user guide, development, editor design, branding, translation glossary |

## 2. Ports and addresses

| Port | Where | Purpose |
| --- | --- | --- |
| 80/tcp | server | redirect to 443, plus `/ca.crt` |
| 443/tcp | server | admin WebGUI, `/control`, admin API, admin WS (cert: local CA leaf or uploaded) |
| 7443/tcp | server | device API + device WS (cert: device identity, pinned) |
| 7444/udp | server | discovery responder |
| 8443/tcp | client | client WebGUI (HTTPS; plain HTTP on same port → redirect) |
| 7445/udp | client | LAN time exchange of a zone's players without server (HMAC) |
| 127.0.0.1:7600 | client | player app + local assets + player WS (never exposed) |

Ports 80/443 are fixed for the server WebGUI. Other ports are configurable in the config
file (restart required; shown read-only in the UI).

The server may run outside the players' network (data centre, cloud VM). Then 443 and 7443
must be reachable; discovery (7444/udp) is LAN-only and players use a manual address or host
name (`OS_SERVER`, client installer `--server`). Nothing in the device link depends on being
in the same network.

## 3. Data flows

**Live (seconds):** operator → `POST /api/v1/live/...` → transaction (state + audit) →
live hub computes full zone live state → WS `live.state` to each connected device of the
zone and `live.changed` to admin sockets → agent persists `live-state.json` → player WS →
renderer updates affected rows only.

**Content (minutes):** publish/edit/delete → deploy builder recomputes the zone bundle(s)
→ if the canonical hash changed, a new immutable deployment row → WS `deploy.available`
(or `deploy.cleared`) → agent fetches manifest, checks disk, downloads missing blobs with
Range, verifies SHA-256 → atomic switch of `deployment-state.json` → reports via
`deploy.progress` → player receives the new bundle via loopback WS (only when the hash
changed).

**Schedules:** the agent evaluates the ruleset of the active deployment every 15 s and at
each window boundary using corrected time (server offset) in the configured IANA zone. The
server evaluates the same rules for the admin UI ("what is running now").

**Pairing:** agent (no credentials) discovers server or uses manual address → TOFU fetch of
the identity cert SPKI → `POST /device/v1/pair/request` (hardware ID, name, version, IPs) →
server returns PIN + pairing ID → player shows PIN, IPs, short fingerprint → admin claims
in UI (name, zone, scale mode) → agent polls `GET /device/v1/pair/status` → receives device
ID + token (once) → wipes previous server data, stores token + pinned SPKI → connects WS.
Delete/re-pair on the server → token revoked → WS rejected with `revoked` → agent wipes
and returns to pairing. Re-pair keeps the device row (same hardware ID → same device).

## 4. Process rules

- Every connection handler and background job is isolated (`recover`, logged); a bad
  device or request can never stop the server.
- All writes that belong together run in one SQL transaction.
- Every long-running structure is bounded (maps with caps, rings, retention counts).
- Config is validated at start; invalid config aborts with a clear message.
- Graceful shutdown on SIGTERM: stop accepting, close WS with code 1001, flush, exit.
- Logs: `log/slog` JSON, rotating files (10 MB × 5) in the data dir, plus stderr.

## 5. Contracts

Go types in `internal/contracts` are the source of truth; TS mirrors live in
`web/packages/contracts`. Both validate the fixtures in `testdata/contracts`.

### 5.1 Common

- IDs: UUIDv7 strings. Timestamps: RFC 3339 UTC strings. Money: `{ "amount": 1250,
  "currency": "EUR" }` (minor units). Durations: milliseconds (integers).
- Version: SemVer `MAJOR.MINOR.PATCH[-pre]`, parsed strictly (no `v` prefix, no
  whitespace, pre-release/build identifiers only `[0-9A-Za-z-]` separated by single dots,
  ≤ 64 characters; release versions carry no build metadata) because versions name
  directories. `protocol` (integer, device link) = 1.
- Product status: `"AVAILABLE" | "UNAVAILABLE" | "SOLD_OUT"` end-to-end, never reduced.
- Zone state: `"OPEN" | "CLOSED"`. Roles: `"admin" | "operator" | "user"`.
- Errors (HTTP): `{ "error": { "code": "snake_case", "message": "English fallback",
  "params": {…} } }`; UI translates `code` via `errors.<code>`.

### 5.2 Slide document (`contracts/document.go`)

```jsonc
Presentation {
  id, name, width, height,                  // design pixels, 16..7680
  typography: { heading: TextStyle, item: TextStyle, description: TextStyle, price: TextStyle },
  slides: Slide[]
}
Slide {
  id, name, hidden: bool,
  duration: { mode: "fixed", ms } | { mode: "video" , maxMs },   // "video" = until background video ends
  background: { type: "color", color }
            | { type: "gradient", angle, stops: [{ color, at }] }      // linear, 2..5 stops
            | { type: "image", assetId, fit: "contain"|"cover"|"fill", color }
            | { type: "video", assetId, fit, color, muted: true },
  transition: { type: "cut"|"fade"|"slide"|"zoom", ms, direction: "left"|"right"|"up"|"down" },
  elements: Element[]                       // array order = z-order (bottom → top)
}
ElementBase { id, type, name, x, y, w, h, rotation, opacity (0..1), locked, hidden,
              pinned (fixed during transitions), groupId? }
Element =
  text      { doc: RichDoc, style: TextStyle, valign: "top"|"middle"|"bottom",
              padding: [t,r,b,l], fill?: color, autoShrink: bool }
| image     { assetId, fit: "contain"|"cover"|"fill", slot?: placeholder name (§5.4 images) }
| video     { assetId, fit, loop?: bool (absent = true), muted?: bool (absent = true) }
| audio     { assetId, loop?: bool (absent = false), volume: 0..1 }
| shape     { shape: "rect"|"ellipse"|"line"|"arrow", fill?: color,
              stroke: { color, width, dash: "solid"|"dashed"|"dotted" }, radius }
| productList { source: { kind: "all"|"categories"|"products", ids: [] },
              columns: 1..4, fields: { name, quantity, description, price: bool, variants?: bool (absent = shown) },
              categoryHeadings: bool, subcategoryHeadings: bool, scale: 0.25..4,
              categorySpace?, subcategorySpace?: bool (a hidden heading keeps its space),
              rowGap, columnGap, priceAlign: "right"|"left", overrides?: {…TextStyle partials} }
| product   { productId, fields, scale }
| clock     { format: "HH:mm"|"HH:mm:ss"|"h:mm a"|"h:mm:ss a", date: "none"|"short"|"long",
              style: TextStyle, align, valign }
| ticker    { source: "text"|"zone", text, style: TextStyle, fill?: color, speed (design px/s),
              direction: "left"|"right" }
TextStyle { font (family id), size, color, bold, italic, underline, strike,
            highlight?: color, letterSpacing, lineHeight, align: "left"|"center"|"right"|"justify",
            outline?: { color, width }, shadow?: { color, dx, dy } }   // no blur, by design
RichDoc { paragraphs: [{ align?, bullet?: "none"|"disc"|"number",
                         runs: [{ text, marks?: Partial<TextStyle subset> }] }] }
```

Validation rules (server rejects otherwise): ≤ 1 video element per slide in addition to a
video background; ≤ 1 audio element; ≤ 200 elements per slide; colors `#rrggbb` or
`#rrggbbaa`; fonts must exist (bundled or uploaded); assetIds must exist and have the right
kind; numeric ranges as listed.

### 5.3 Playlist

```jsonc
Playlist { id, name, items: [ PlaylistItem ], screens?: 2..16 }
PlaylistItem { id, kind: "presentation"|"slide"|"media", refId,
               presentationId? (for "slide"),
               play: { mode: "duration", ms } | { mode: "repeat", count },   // exactly one
               fit?: "contain"|"cover"|"fill",                               // media only
               cells?: [ { kind: "slide"|"media", refId, presentationId?, fit? } | null ],
               window?: Window }                                             // §5.4, absent = always
```
Images: only `duration`. Single slides: their own slide duration × `repeat` or `duration`.
Time window of an item: the item plays only while its window is active (same rules and
validation as a rule window, server time zone; errors under `items[n].window.*`); the others
keep playing. `schedule.ActiveItems` returns the ids of the items that play at a moment and
the anchor of the synchronous playback: the latest start or end of an item window after the
anchor of the playlist itself (looked for up to 8 days back), so the playlist starts over
from its first playing item when the set changes and every screen switches at the same
moment. `schedule.Deployment.Evaluate` applies it to the resolved playlist (agents and the
zone preview alike); no item playing = nothing is shown. Playlists without item windows play
all items (`items` null).
Several screens: `screens` tracks; `cells` hold tracks 2…n (`null` = like
track 1). Every step is a slide or a medium with a fixed `duration` (shorter videos loop);
the screen at place n plays track n, a place beyond the tracks track 1.

### 5.4 Time schedule rule

```jsonc
Rule { id, revision, name, scope: "zone"|"global"|"default", zoneId?,
       window?: { days: [1..7] (ISO, 1=Mon, day of window start), start: "HH:MM", end: "HH:MM",
                  from?: "YYYY-MM-DD", until?: "YYYY-MM-DD" },
       playlistId?: string, groupPlaylists?: [{ groupId | "ungrouped", playlistId }],
       prices: [{ productId | categoryId, price: Money }],
       ticker?: { hide?, text, templateId?, template?: TickerTemplate (resolved in manifests) },
       images?: [{ slot, assetId }], enabled, eventId?, eventPart? }
Event { id, revision, name, window: Window, enabled,
        changes: [{ zoneIds: [], allZones?, playlistId?, groupPlaylists?, prices, ticker?, images? }] }
```
A rule changes only what it sets – the playlist of all screens, of single
display groups of its zone (or the screens without group), prices, showing or hiding the
ticker. Per thing the first active rule in the order below wins; for a device a rule
counts when it sets a playlist for its group or for all screens (the group entry wins
inside a rule). Windows of the same scope may overlap unless both rules change the same
thing (`window_overlap` with `change`). The evaluation also returns the anchor of the
synchronous playback (`since`): the start of the supplying rule's window, midnight for a
default rule, the zone's `stateChangedAt` for CLOSED; CLOSED uses the group's own closed
playlist when it has one.
Ticker: the first active rule with a ticker in the same order as playlists
(zone window → global window → default) shows it over the zone's screens; none while the
zone is CLOSED. A rule needs a playlist, a price, a ticker or an image.
Images: an image element with a `slot` (placeholder name, ≤ 60 characters, spaces around it
do not count) shows the image a rule sets for that name while the rule is active – per
placeholder the first active rule wins, in the order of prices (zone window → global window
→ default), also while CLOSED; overlapping rules may not swap the same placeholder
(`image:<slot>`). Only images can be placeholders (`slot` on other elements:
`must_be_empty`); a rule image must be an image in the media library (`unknown_asset`,
`wrong_asset_kind`), each placeholder once per rule, at most 50. Rules keep them in
`schedule_images` and as `content_refs` (owner type `schedule`), so the media library shows
the rule as a user and an image in use is not "unused"; deleting the image for good removes
the swap. Manifests ship the images like slide images and leave out swaps whose image is not
shippable (in the trash) – the placeholder keeps its own image. The evaluation returns
`images` (placeholder → asset id); agents send them with `live`, the zone preview with its
answer. Screens and the zone preview show the swapped image, the editor and thumbnails the
element's own. `GET /api/v1/schedules/slots` lists the placeholder names of the
presentations the user can see (drafts) with those presentations, for the rule dialog and
the editor.
Events: one time window with several changes – e.g. zones 1–3 get playlist A, zone 4
playlist B with a ticker. Every change sets what a rule sets for some zones, or for all zones;
`Event.Rules()` turns it into one zone rule per zone (a change of all zones: one global rule)
that shares the event's name, window and switch and carries `eventId` and `eventPart` (the
number of the change). Screens, manifests, the zone preview and the overlap checks see only
these rules – an event needs no new agent. `schedule_events` keeps name and revision; the
rules are written only through `POST/PATCH/DELETE /api/v1/schedule-events` (PATCH takes any of
name, window, enabled, changes with the event's revision; `PATCH/DELETE /api/v1/schedules/{id}`
of a rule of an event: 409 `part_of_event`). A save checks every rule like a rule of its own
(rights, references, overlaps – also between the changes of the event: two changes that set
the same thing in a zone are `window_overlap` with `part` and `zoneId`; field errors are named
`changes[n].…`) and keeps the id of a rule for the same change and zone. Display group
playlists need a change of one zone. `POST` with `replaceRule { id, revision }` turns a
standalone rule with a window into an event (it keeps its id). Operators limited to zones see
the changes of their zones and change an event only when they may change all its zones; a
change of all zones needs the right for global rules. `GET /api/v1/schedule-entries` lists
for the schedule page the events and the standalone rules with a window (as events with one
change, `kind: "rule"`), sorted by start time, each with `editable`, plus the default rules.
Resolution (first match wins): 0) zone CLOSED with closed playlist, 1) active zone window
with valid playlist, 2) active global window with valid playlist, 3) zone default rule with
valid playlist, 4) nothing → cleared. Price per product: zone window → global window →
default rule → base price. A deleted/archived playlist does not count; the rest of the rule
(prices, ticker) still applies. `end <= start` crosses midnight.
Period: `from`/`until` are dates in the server time zone, inclusive, either may be open; without
both the window repeats every week. An occurrence counts when it starts on a day of the period
(22:00–02:00 on the last day still runs into the next day). `until` before `from` is
`before_from`; a period shorter than a week must contain one of the weekdays
(`no_day_in_range`). The overlap check compares the weekly pattern first, then the actual
occurrences on the days both periods share, so two happy hours on different Saturdays do not
collide (`schedule.Overlaps`). Agents evaluate the period themselves; an agent older than the
manifest's `minAgentVersion` keeps its last deployment, so it never repeats a dated window
every week.
A category price applies to every product of the category and of its subcategories in the
server currency (other currencies keep their price); inside a rule the product's own price
comes before its subcategory's, which comes before its category's. The server expands category
prices into product prices (`schedule.ExpandPrices`) for manifests, `now` and the overlap check,
so devices only ever see product prices; manifests are rebuilt when products or categories
change. A category with schedule prices cannot be deleted (`category_in_rules`).
A screen evaluates its deployment with `schedule.Deployment.Evaluate` (rules, closed
playlists of the zone and its group, only playlists contained in the deployment). The zone
preview of the WebGUI uses the same function on the server: `GET /api/v1/zones/{id}/preview
?at=&state=` builds the zone's manifest now and returns it with the zone's live state, the
schedule prices and ticker, and every screen (each device with group, place, size and
connection; display groups without device with one place per track) with its playlist and
anchor at `at` (RFC 3339 or local `YYYY-MM-DDTHH:MM`; `state` OPEN/CLOSED simulates the
zone state). The browser renders each screen with the player's stage, sequencer and ticker
overlay, its clock running on from `at`.

### 5.5 Deployment manifest (`GET /device/v1/deployments/{id}`)

```jsonc
Manifest {
  id, zoneId, hash (sha256 of canonical JSON without id/hash/builtAt), builtAt,
  minAgentVersion,                        // = server version; mismatch → not sent
  timezone,
  closedPlaylistId?,
  groups?: [{ id, name, closedPlaylistId? }],   // display groups of the zone
  rules: Rule[],                          // zone + global + default rules of the zone
  playlists: Playlist[],                  // all reachable playlists (published)
  presentations: Presentation[],          // published snapshots referenced by playlists
  products: { imageAssetIds: [] },        // product images to cache
  assets: [{ id, revision, kind: "image"|"video"|"audio"|"font", sha256, size, mime,
             variant: "orig"|"v1080"|"v1080h"|"v720"|"i1920", url }],
  fonts: [{ family, files: [{ url, sha256, size, weight, style }] }]   // uploaded fonts only
}
```
Cleared target: WS `deploy.cleared { reason }`. Agent state file keeps `active`,
`previous`, `pending`.

### 5.6 Live state (`live.state` payload)

```jsonc
LiveState {
  zone: { id, name, state: "OPEN"|"CLOSED", stateChangedAt? },   // anchor of CLOSED content
  ticker: { text: "", visible: false, template },  // always empty: tickers come from schedule rules (kept for older players)
  categories: [{ id, parentId?, name, sort }],
  products: [{ id, name, description, categoryId, type: "drink"|"food"|"other",
               quantity?: { value, unit: "ml"|"cl"|"l"|"g"|"kg"|"pcs" },
               price: Money,                       // base price; schedule prices from rules
               status: "AVAILABLE"|"UNAVAILABLE"|"SOLD_OUT",   // effective (zone override → global)
               imageAssetId?, showImageInsteadOfName: bool, sort,
               variants?: [{ id, name, status }] }],   // in order; status effective like products
  serverTime
}
TickerTemplate { font, size, color, background, speed, direction, height, position: "top"|"bottom" }
```
Variants share the product's price and are shown below the name like the description,
separated by commas (`fields.variants`); a sold-out variant is struck through on its own, an
UNAVAILABLE one is left out. Their status is global with zone overrides like products
(`product_variants`, `zone_variant_status`; `POST /api/v1/live/variants/{id}/status` with
the rules of the product status). A product whose offered variants are all SOLD_OUT is sent
as SOLD_OUT.

### 5.7 Device link messages (WS `/device/v1/ws`, JSON)

Envelope: `{ "t": "<type>", "id": "<uuid>"?, "p": {…} }`.

Server → agent: `welcome { deviceId, serverVersion, protocol, serverTime, versionMatch }`,
`device.config { name, zoneId?, scaleMode: "contain"|"cover"|"none", blackout, display:
{ width, height, refresh, rotation, custom }, perf: "auto"|"low"|"standard"|"high",
hwVideo: "auto"|"on"|"off" (auto = on for Raspberry Pi with its own Chromium, else off),
plasmaShift, webguiPasswordHash?, groupId?, position?, clockKey? }` (display group, place
and the zone's key for the LAN time exchange), `live.state`,
`deploy.available { id, hash }`, `deploy.cleared`, `action { id, name, params }`,
`update.offer { version, url, sha256, size }` (the agent installs it only when sha256/size
equal the values of the signed release metadata, §7.1 `update/release`), `revoked`,
`time.pong { seq, t0, server (unix µs) }` (answer to `time.ping`).

Agent → server: `hello { version, protocol, hardwareId, activeDeploymentId,
activeSource: { kind: "playlist"|"closed"|"cleared", playlistId?, ruleId? }, ips }`,
`status { metrics… }` (every 30 s, at once after a blackout/display change was applied),
`deploy.progress { id, state:
"preparing"|"ready"|"active"|"failed", done, total, error? }`, `action.result { id, ok,
error?, data? }`, `update.progress { version, state, error?, log? }`, `time.ping { seq, t0 }`
(clock measurement: a burst of five every minute, the shortest round trip wins).

Well-known status keys (all optional, older agents send fewer): `version, os, arch, ips,
mode, player, playerRestarts, activeSource, activeDeploymentId, cpu, ramUsed, ramTotal,
temperature, power?, video { hw, path?: "v4l2"|"vaapi-vulkan", fallback?: "decode_errors",
fallbackAt?, gpu?: "hardware"|"software"|"lost", gpuCrashes?, gpuRecoveries?, gpuLostAt? }
(gpu = what Chromium really renders with: a player that lost the GPU is restarted, at most
3 times per hour, then it reports "lost" → alert gpu_lost), uptime, diskTotal, diskFree, cacheBytes, logsBytes, sync { state, done,
total, error? }, update?, display { output, width, height, refresh, rotation, modes:
[{ width, height, refresh: [Hz…], preferred?, current? }] }, applied { blackout, display,
displayMode, displayBusy?, displayError? }` (what the agent made of the last
`device.config`: the admin shows a change as pending until it is confirmed) and `caps`
(e.g. `clean_cache_preview`: `action clean_cache` accepts `params { dryRun: true }` and
only reports `{ deleted, freedBytes, partial, partialBytes, cacheBytes }`; the server sends
a dry run only to agents with this capability), `clock { source: "server"|"peer"|"local",
offsetMs, rttMs, leader?, ageS }` (time used for synchronous playback), `model` (hardware
model, e.g. "Raspberry Pi 3 Model B Rev 1.2"; the admin marks unsupported boards),
`network { interfaces: [{ name, kind: "ethernet"|"wifi", connected, ipv4?: ["a.b.c.d/n"],
method?: "dhcp"|"static", speedMbps?, ssid?, signalDbm?, freqMHz? }], pending? }` (pending:
a change made in the client WebGUI waits for its confirmation).

Unknown types are ignored and logged. Max message size 1 MiB (server side), 8 MiB (agent
side for live state). Invalid messages are counted per connection; > 20 invalid in 60 s →
disconnect (other devices unaffected).

### 5.8 Player link (loopback WS `/ws`, agent ↔ player)

Agent → player: `mode { kind: "searching"|"pairing"|"standby"|"playing"|"cleared"|
"blackout"|"updating", pin?, ips, webguiUrl, fingerprint?, notice? }`,
`bundle { hash, manifest }` (only on change), `source { playlistId | null, reason, anchor?,
position, items }` (anchor: ms epoch of the timeline start – every screen plays (now − anchor)
mod length on the corrected clock; position: the track of a playlist for several screens;
items: the ids of the items that play now, null = all – items with a time window outside of
it are left out, §5.3),
`live { LiveState, prices, ticker, images }` (prices = schedule-effective prices map; images
= placeholder → asset id of the active rules), `config
{ scaleMode, perf, plasmaShift, showIpOverlay }`, `cmd { name: "reload"|"blackout"|… }`,
`versionNotice { text? }`, `networkNotice { text? }` (shown until a network change is
confirmed; names the WebGUI addresses).
Player → agent: `ping { heap, fps, item }` (every 5 s; `fps` = frames the browser drew
since the last ping), `log { level, msg }`.

The kiosk watchdog restarts the browser (with backoff) when it exits, sends no ping for 30 s
(90 s after start), draws no frame for 60 s while a screen shows the picture (a stuck
compositor or graphics driver: the screen looks frozen or black although the page runs; the
log names the item that was playing), stops answering CDP, uses too much memory or lost its
GPU. The screen watch of the agent looks at the primary output every 30 s: a screen that is
connected but whose output is off (the X server left it off after the screen went away for a
moment – an HDMI splitter syncing again, a TV switched off and on) is switched on again with
the saved mode; every change (disconnected, output off, picture again) is logged.

### 5.9 Release

```
opensignage-<v>-linux-amd64.tar.gz | -linux-arm64 | -linux-armv7
release.json  { version, date, notes, packages: [{ os, arch, file, sha256, size }], minUpgradeFrom }
SHA256SUMS, SHA256SUMS.sig (Ed25519 over SHA256SUMS, base64)
opensignage-<v>-bundle.tar (all of the above, for offline upload)
```
Package layout: `VERSION`, `bin/opensignage-server`, `bin/opensignage-agent`,
`bin/opensignage-netctl`, `share/fonts/…`, `install/…`.

Trust: the server accepts releases signed by a built-in key or a key the admin added in
the settings. Devices never rely on the server for trust: before installing an offered
package the agent fetches the signed metadata (`GET /device/v1/update/release`), verifies
`SHA256SUMS.sig` with its built-in keys plus `OS_TRUSTED_KEYS` of its own `agent.env`
(client installer `--trusted-key`), requires `release.json` to name exactly the offered
version and takes checksum and size of its package only from the signed data (otherwise
`update.progress failed signature_invalid`). Keys added in the server settings therefore
do not extend device trust; a release signed only with such a key must also be given to
the devices via `--trusted-key`/`OS_TRUSTED_KEYS`.

## 6. Storage layout

Server (`/var/lib/opensignage`): `db/opensignage.db`, `blobs/sha256/xx/<hash>`,
`variants/…`, `thumbs/…`, `fonts/custom/…`, `tmp/`, `backups/`, `updates/`, `logs/`,
`tls/`, `server.lock` (exclusive flock: held by `serve` for its lifetime and by
`rollback` while it works). Binaries: `/opt/opensignage/releases/<v>/`, symlinks
`current`, `previous`.
Config: `/etc/opensignage/server.env` (validated).

Settings (`settings` table, one JSON row, factory values for missing fields) include the
presentation defaults: format, background and transition of new slides, font and color of
new texts, typography of new presentations. The server builds new presentations from them;
the editor reads them (`GET /api/v1/settings`, operators and up) for new slides and texts.
They are validated like a document, their fonts must exist and count as used.

Client (`/var/lib/opensignage-agent`): `state/*.json`, `cache/blobs/<sha256>`, `logs/`,
`chromium/` (profile). Binaries: `/opt/opensignage-agent/releases/<v>/` + symlinks.
Config: `/etc/opensignage/agent.env`.

### 6.1 Client network settings

- **Privileges:** the agent runs as the unprivileged service user. The installer puts the
  helper root-owned at `/usr/lib/opensignage-agent/opensignage-netctl` and allows exactly
  two commands with sudo: `systemctl reboot` and this helper. The helper accepts fixed
  commands (`version`, `apply` with strict JSON on stdin, `confirm`, `cleanup`,
  `uninstall`, `scan IFACE`, `firmware`, `install-firmware PACKAGE`), validates every input
  again (interface must exist and match its kind, addresses, SSID, passphrase, country) and
  installs only firmware packages of a fixed list. It answers one JSON object. In-app
  updates do not replace it (they run without root): the agent asks for its protocol
  (`version`) and the WebGUI asks to run the installer again when it is missing or older.
- **Backends:** the helper follows the system: NetworkManager when it runs (Raspberry Pi
  OS), otherwise ifupdown with `wpa_supplicant` (Debian). `ifup` runs in a systemd scope of
  its own (`systemd-run --scope`): the daemons it starts (dhcpcd, wpa_supplicant) would
  otherwise belong to the agent's service and stop with it at its next update or restart. For scans and Wi-Fi changes it
  switches the radio on – the rfkill soft block and NetworkManager's own Wi-Fi switch, both
  off as Raspberry Pi OS ships – and sets the country of the radio rules (`iw reg set`; for a
  scan the one in effect, else the one of the time zone: with the world rules 5 GHz networks
  are missing).
- **IPv6** stays as it was: NetworkManager profiles use `ipv6.method=auto`. The ifupdown
  stanza of OpenSignage replaces every stanza of the interface, so it carries the system's
  `inet6` stanza over; without one, a fixed IPv4 address gets `inet6 auto` (with DHCP,
  dhcpcd configures IPv6 itself). dhcpcd switches the kernel's IPv6 addresses off on its
  interfaces (`addr_gen_mode` 1), so the helper sets the default back when it takes an
  interface over with a fixed address.
- **Pending until the next login:** `apply` makes the change active without touching the
  system's configuration: ifupdown brings the interface up from a stanza in
  `/run/opensignage-net/`, NetworkManager gets a profile in `/run/NetworkManager/
  system-connections/`. With ifupdown, static DNS servers go into a marked block of
  `/etc/resolv.conf` and `resolv.conf.head` (dhcpcd puts the head on top of what it writes;
  the stanza also carries `dns-nameservers` for resolvconf, and a symlinked resolv.conf is
  left alone); `/var/lib/opensignage-net/unconfirmed/` notes which files the change
  touched. The WebGUI ends all sessions and the player shows
  `networkNotice` with the WebGUI addresses. The next successful login runs `confirm` (it
  waits up to 10 s for a change still being applied; after that it leads to the network
  page, which reloads itself until the change is done and then offers *Save now* – the same
  `confirm`): the
  stanza goes to `/etc/network/interfaces.d/opensignage-<iface>` (the system's stanzas for
  the interface are commented out with `#opensignage# `, the originals kept in
  `/var/lib/opensignage-net/original/`), the Wi-Fi settings to
  `/etc/wpa_supplicant/opensignage-<iface>.conf`, or the NetworkManager profile becomes
  permanent as `opensignage-<iface>` and replaces the other profiles of the interface; a
  summary without the passphrase is kept in `/etc/opensignage/network/`.
- **A change that does not come up** (`ifup` or `nmcli connection up` fails) is undone at
  once – except a Wi-Fi network that is not in range (NetworkManager: "network could not be
  found"; ifupdown: wpa_supplicant keeps searching and dhcpcd waits for the link): it stays,
  so Wi-Fi can be set up in advance, and the system joins it when it appears. Otherwise
  the pending files of the interface go, the DNS block is set back (or rewritten for the
  changes still pending) and the interface comes up with its settings on disk
  (`ifup IFACE`, `nmcli device connect IFACE`). The agent keeps the error; the next login
  leads to the network page, which shows it. A Wi-Fi network that refuses the password
  (NetworkManager: "Secrets were required") becomes `passphrase`/`rejected` in the agent
  (`netmgr`), so the page says so in plain words.
- **Restart without confirmation:** `/run` is empty, the system starts with its previous
  configuration and the agent runs `cleanup`: the DNS block of the touched files gets the
  servers of the confirmed settings again (or goes); what dhcpcd wrote stays.
- **Uninstall:** `uninstall` does the same for an unconfirmed change; confirmed settings stay
  so that the device stays reachable.

## 7. Server modules and ownership

Each module is a package `internal/server/<name>` with a constructor `New(app *core.App)`
and is registered in `internal/server/app/mod_<name>.go` via `app.Register(...)` in an
`init()`. Interfaces a module may implement: `Routes(*core.Router)` (WebGUI API on 443),
`DeviceRoutes(*http.ServeMux)` (device channel on 7443), `Run(ctx)` (background loop,
restarted on panic). Pattern to copy: `internal/server/users`.

| Module | Owns (writes) | Publishes events |
| --- | --- | --- |
| `users` | users, sessions, user_zones, audit (view) | users |
| `system` | settings, certificates, backup/restore, storage dashboard | settings |
| `media` | media_*, blobs, uploads, font_faces | media, content |
| `content` | presentations*, playlists*, content_refs | content |
| `catalog` | categories, products, product_variants, zone_product_status, zone_variant_status, zones, ticker_templates, schedule_* (rules, events), content_refs of products and rules | products, zones, live, content |
| `devices` | devices, pairing_requests, deployments*, device_deployments, live hub, device link | devices |
| `updates` | releases, update_runs, device_updates, device_platforms, settings.trustedKeys, `<data>/updates/` (incl. `update-state.json`) | updates |

Rules: a module reads any table but writes only its own. Cross-module reactions go through
the event bus (`core.Bus`): e.g. `catalog` publishes `live{zoneId}` after a product status
change, `devices` recomputes and pushes the live state; `content`/`media`/`catalog`
publish `content` after publish/delete, `devices` rebuilds affected deployments
(debounced 500 ms). Every write that changes visible state writes an audit entry in the
same transaction (`core.Audit`).

API conventions (443): JSON, `/api/v1/<resource>`, list responses `{ "<plural>": [...] }`,
optimistic concurrency via `revision` (409 `conflict` when stale), validation errors 422
`invalid_field {field, reason}`, all handlers via `core.Router.Role(pattern, minRole, h)`.
Role `user` may only touch zones in `Principal.ZoneIDs` (`p.CanZone`).

Rights (`core/rights.go`, `access`): an operator has scope `all` (everything) or `zones`
(user_zones with `view`|`edit` per zone, plus `can_create`, `media_right`
`use`|`upload`|`manage`, `products_right` `view`|`edit`, `devices_right`). Routes registered
with `Router.Role` refuse operators limited to zones (default deny); `Router.Scoped` lets them
through to handlers that check their rights. Content rights follow usage: a playlist runs in
the zones of its zone/default rules, display group playlists and closed playlists (a global
rule: everywhere), a presentation where its playlists run (draft or published); it is
editable when it runs only in zones the operator may edit, or was created by the operator
(`created_by`) and runs nowhere. `POST /api/v1/{presentations|playlists}/{id}/copy-for-zone
{zoneId}` gives a zone its own copy (published content, the zone's rules repointed).
Media: `uploaded_by`/`created_by` decide what `upload` may rename, move or replace.

### 7.1 Device channel REST (port 7443)

| Endpoint | Auth | Purpose |
| --- | --- | --- |
| `POST /device/v1/pair/request` `{hardwareId, hostname, version, os, arch, ips, screen}` | none | → `{pairingId, pin, secret, expiresAt}`; PIN 6 digits, valid 24 h, re-request refreshes |
| `GET /device/v1/pair/status?id=&secret=` | secret | → `{state: pending|claimed|expired, deviceId?, token?}` (token exactly once) |
| `GET /device/v1/ws` | Bearer | device link WebSocket (§5.7) |
| `GET /device/v1/deployments/{id}` | Bearer | manifest (only deployments of the device's zone) |
| `GET /device/v1/blobs/{sha256}` | Bearer | blob download with Range; only blobs of the device's deployments |
| `POST /device/v1/screenshots/{requestId}` | Bearer | JPEG upload answering a screenshot action |
| `GET /device/v1/update/package?version=&os=&arch=` | Bearer | release package with Range (stable across versions) |
| `GET /device/v1/update/release?version=` | Bearer | signed metadata of a ready release: `{version, release, sums, sig}` = `release.json`, `SHA256SUMS`, `SHA256SUMS.sig` byte for byte (base64); 404 `no_package` otherwise |

Device token: 32 random bytes hex, stored as SHA-256 in `devices.token_hash`. Revoked
(`NULL`) → WS closes with code 4401 and HTTP returns 401 `revoked`; the agent then wipes
server data and re-enters pairing.

### 7.2 Media variants

| Kind | Variants | Rule |
| --- | --- | --- |
| image | `orig`, `i1920` (if wider/taller than 1920), `i512` (product images and slide thumbnails, keeps transparency), `thumb` (320 px JPEG for the media library, transparency on grey) | originals > 3840 px are downscaled into `orig` on ingest; SVG kept as is |
| video | `v1080` (H.264, yuv420p, ≤1920×1080, the source frame rate up to 60 fps – level 4.1, 4.2 above 30 fps –, AAC, faststart; remux of the original when it already conforms), `v1080h` (≤1920×1080 at half the frame rate, 25/30 fps; made when the source is larger than 720p and faster than 30 fps), `v720` (proxy, ≤1280×720, 25/30 fps: 50 → 25, 60 → 30; made when the source is larger than 720p or faster than 30 fps), `poster` (JPEG), `thumb` | players with perf `low` (Raspberry Pi 3) use `v720`, `standard` (Raspberry Pi 4/5) `v1080h` if present, else `v1080`, `high` (x86) `v1080` (the Raspberry Pi 4 drops frames with 1080p50/60). Videos processed by a version without `v1080h` are processed again once at the next server start |
| audio | `a` (AAC in M4A, or the original when MP3/AAC) | |

## 8. Updates

- *Settings → Updates* checks the GitHub releases of the update source (hint only, also
  daily), downloads a release (all packages, resumable) or accepts the offline bundle, and
  verifies `SHA256SUMS.sig` against the built-in and admin-added keys before anything is used.
- **Server:** database backup (`VACUUM INTO`, `backups/pre-update-*.db`) and config copy →
  package extracted to `releases/<v>` (every file and directory fsynced, so a power cut right
  after the switch cannot leave a release whose data never reached the disk) →
  `update-state.json` → `previous`/`current` switched → restart. The new version migrates and runs a self-test; on failure (or more than two
  starts) it restores the backup and switches back itself. If it crashes before that,
  systemd's `OnFailure` runs `<previous>/bin/opensignage-server rollback` as the service user
  (the command refuses to run as root and only accepts an update state that names the
  configured database, a backup in `<data>/backups/` and releases of its own installation).
  `serve` and `rollback` share the exclusive lock `<data>/server.lock`: the rollback waits
  for a restarted server (up to 2 minutes, then it gives up without changes) and the server
  waits for a running rollback (up to 10 minutes); a server process that waited while its
  version was rolled back exits, so the restored version starts.
- **Players:** the server offers each device its package (`update.offer`, package served from
  the update store with Range), one device per zone at a time; a failure or a device that
  does not return with the new version within 10 minutes stops the rollout. The agent first
  fetches the signed metadata (`GET /device/v1/update/release`), verifies it with its own
  keys (§5.9) and installs only the package whose checksum and size the signed data names –
  side by side (extracted with fsync, like the server), with a health check and its own
  rollback. After a rollback the previous
  version reports `update.progress rolled_back` with `log`: the last lines of the agent log
  from the start of the update on (kept in memory at start, from before this run wrote
  anything) and the crash output of the failed version (`<data>/logs/crash.log`, written by
  the Go runtime via `debug.SetCrashOutput`), at most 12 KiB. The server keeps it with the
  device's update (`params.log` of the stored error); the problems list shows "update
  failed" with the reason and that log, so a failed update can be diagnosed without access
  to the device.
- The server follows asset URLs and redirects only via https to `github.com`,
  `api.github.com` and `*.githubusercontent.com`.
- The rollback paths can be exercised with test builds (`-tags=opensignage_selftest_fail`:
  the self-test always fails; `-tags=opensignage_crash_on_start`: crashes on every start).
  Such builds are never published.
