-- Images swapped by time schedule rules: while the rule is active, every image element of
-- the zone's presentations whose placeholder (slot) has this name shows the asset instead
-- of its own image. Deleting the asset for good removes the swap.
CREATE TABLE schedule_images (
  rule_id  TEXT NOT NULL REFERENCES schedule_rules(id) ON DELETE CASCADE,
  slot     TEXT NOT NULL,
  asset_id TEXT NOT NULL REFERENCES media_assets(id) ON DELETE CASCADE,
  PRIMARY KEY (rule_id, slot)
);
CREATE INDEX schedule_images_asset ON schedule_images(asset_id);
