-- Browser-only TV displays (smart TVs, tablets, kiosks) and their PIN pairings.
-- Separate from `devices` so agent players, updates, alerts and hardware metrics stay untouched.

CREATE TABLE web_displays (
  id           TEXT PRIMARY KEY,
  name         TEXT NOT NULL,
  zone_id      TEXT REFERENCES zones(id) ON DELETE SET NULL,
  group_id     TEXT REFERENCES display_groups(id) ON DELETE SET NULL,
  position     INTEGER NOT NULL DEFAULT 1,
  scale_mode   TEXT NOT NULL DEFAULT 'contain' CHECK (scale_mode IN ('contain', 'cover', 'none')),
  rotation     INTEGER NOT NULL DEFAULT 0 CHECK (rotation IN (0, 90, 180, 270)),
  blackout     INTEGER NOT NULL DEFAULT 0,
  token_hash   TEXT NOT NULL UNIQUE,           -- sha256 hex of bearer/cookie token
  last_seen_at TEXT,
  created_at   TEXT NOT NULL,
  updated_at   TEXT NOT NULL
);
CREATE INDEX web_displays_zone ON web_displays(zone_id);

CREATE TABLE web_display_pairings (
  id           TEXT PRIMARY KEY,
  pin          TEXT NOT NULL,
  client_id    TEXT NOT NULL,
  user_agent   TEXT NOT NULL DEFAULT '',
  secret_hash  TEXT NOT NULL,                  -- sha256 hex of client polling secret
  source_ip    TEXT NOT NULL DEFAULT '',
  created_at   TEXT NOT NULL,
  expires_at   TEXT NOT NULL,
  dismissed_at TEXT,
  display_id   TEXT,                           -- set when claimed
  token        TEXT                            -- plaintext token, delivered once then cleared
);
CREATE INDEX web_display_pairings_pin ON web_display_pairings(pin);
