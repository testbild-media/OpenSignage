-- Events: one time window that changes several things at once, e.g. zones 1–3 get playlist A
-- and zone 4 playlist B with a ticker. Every change of an event is stored as rules – one per
-- zone, or one global rule for all zones – that share the event's window, name and switch;
-- event_part numbers the changes. Screens see ordinary rules. Rules without an event are
-- standalone rules.
CREATE TABLE schedule_events (
  id         TEXT PRIMARY KEY,
  name       TEXT NOT NULL,
  revision   INTEGER NOT NULL DEFAULT 1,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
ALTER TABLE schedule_rules ADD COLUMN event_id TEXT REFERENCES schedule_events(id) ON DELETE CASCADE;
ALTER TABLE schedule_rules ADD COLUMN event_part INTEGER NOT NULL DEFAULT 0;
CREATE INDEX schedule_rules_event ON schedule_rules(event_id);
