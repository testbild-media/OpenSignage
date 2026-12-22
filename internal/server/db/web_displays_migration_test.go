package db

import (
	"context"
	"path/filepath"
	"testing"
)

func TestWebDisplaysMigration(t *testing.T) {
	ctx := context.Background()
	d, err := Open(ctx, filepath.Join(t.TempDir(), "db", "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	ver, err := d.SchemaVersion(ctx)
	if err != nil || ver < 20 {
		t.Fatalf("expected schema version >= 20, got %d (err=%v)", ver, err)
	}

	// Create a zone to test FK + ON DELETE SET NULL.
	if _, err := d.W.ExecContext(ctx, `INSERT INTO zones(id, name, created_at, updated_at) VALUES ('z1', 'Bar', 't', 't')`); err != nil {
		t.Fatal(err)
	}
	// Valid web display insert.
	if _, err := d.W.ExecContext(ctx, `INSERT INTO web_displays(id, name, zone_id, scale_mode, rotation, token_hash, created_at, updated_at)
		VALUES ('wd1', 'TV 1', 'z1', 'cover', 90, 'hash1', 't', 't')`); err != nil {
		t.Fatal(err)
	}
	// Duplicate token_hash must fail.
	if _, err := d.W.ExecContext(ctx, `INSERT INTO web_displays(id, name, zone_id, scale_mode, rotation, token_hash, created_at, updated_at)
		VALUES ('wd2', 'TV 2', 'z1', 'contain', 0, 'hash1', 't', 't')`); err == nil {
		t.Fatal("expected duplicate token_hash to fail")
	}
	// Invalid rotation must fail CHECK constraint.
	if _, err := d.W.ExecContext(ctx, `INSERT INTO web_displays(id, name, scale_mode, rotation, token_hash, created_at, updated_at)
		VALUES ('wd3', 'TV 3', 'contain', 45, 'hash3', 't', 't')`); err == nil {
		t.Fatal("expected invalid rotation to fail")
	}
	// Invalid scale_mode must fail CHECK constraint.
	if _, err := d.W.ExecContext(ctx, `INSERT INTO web_displays(id, name, scale_mode, rotation, token_hash, created_at, updated_at)
		VALUES ('wd4', 'TV 4', 'stretch', 0, 'hash4', 't', 't')`); err == nil {
		t.Fatal("expected invalid scale_mode to fail")
	}
	// Deleting the zone sets zone_id to NULL rather than deleting the display.
	if _, err := d.W.ExecContext(ctx, `DELETE FROM zones WHERE id = 'z1'`); err != nil {
		t.Fatal(err)
	}
	var zoneID *string
	if err := d.R.QueryRowContext(ctx, `SELECT zone_id FROM web_displays WHERE id = 'wd1'`).Scan(&zoneID); err != nil {
		t.Fatal(err)
	}
	if zoneID != nil {
		t.Fatalf("expected zone_id NULL after zone delete, got %q", *zoneID)
	}
	// Pairing insert works.
	if _, err := d.W.ExecContext(ctx, `INSERT INTO web_display_pairings(id, pin, client_id, secret_hash, created_at, expires_at)
		VALUES ('wp1', '123456', 'c1', 'sh1', 't', 't2')`); err != nil {
		t.Fatal(err)
	}
}
