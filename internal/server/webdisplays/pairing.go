package webdisplays

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"opensignage/internal/common/ids"
	"opensignage/internal/server/core"
	"opensignage/internal/server/devices"
	"opensignage/internal/server/httpx"
	"opensignage/internal/server/modkit"
)

type pairRequestBody struct {
	ClientID  string `json:"clientId"`
	UserAgent string `json:"userAgent,omitempty"`
}

type pairRequestResp struct {
	PairingID string `json:"pairingId"`
	PIN       string `json:"pin"`
	Secret    string `json:"secret"`
	ExpiresAt string `json:"expiresAt"`
}

type pairStatusResp struct {
	State     string `json:"state"` // pending | claimed | expired
	DisplayID string `json:"displayId,omitempty"`
	Token     string `json:"token,omitempty"`
}

func randomPIN() string {
	var b [4]byte
	for {
		if _, err := rand.Read(b[:]); err != nil {
			panic("crypto/rand failed: " + err.Error())
		}
		n := binary.BigEndian.Uint32(b[:])
		if n < 4294000000 {
			return fmt.Sprintf("%06d", n%1000000)
		}
	}
}

// pairRequest handles POST /api/v1/display/pair/request.
// Enforces global PIN uniqueness across BOTH pairing_requests (agents) and
// web_display_pairings (browsers) inside one SQLite write transaction.
func (m *Module) pairRequest(w http.ResponseWriter, r *http.Request) error {
	ip := clientIP(r)
	if !m.pairRL.allow(ip, time.Now()) {
		return httpx.E(http.StatusTooManyRequests, "pairing_busy", "too many pairing requests")
	}
	var req pairRequestBody
	if err := httpx.Decode(w, r, 16<<10, &req); err != nil {
		return err
	}
	req.ClientID = strings.TrimSpace(req.ClientID)
	if req.ClientID == "" || !printable(req.ClientID, 128) {
		return httpx.Invalid("clientId", "invalid")
	}
	ua := strings.TrimSpace(req.UserAgent)
	if ua == "" {
		ua = r.UserAgent()
	}
	if len(ua) > 300 {
		ua = ua[:300]
	}

	now := time.Now()
	secret := ids.Token(32)
	resp := pairRequestResp{
		PairingID: ids.New(),
		Secret:    secret,
		ExpiresAt: ts(now.Add(pairingMaxAge)),
	}
	err := m.app.DB.Tx(r.Context(), func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(r.Context(), `DELETE FROM web_display_pairings WHERE expires_at <= ?`, ts(now)); err != nil {
			return err
		}
		var fromIP int
		if err := tx.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM web_display_pairings
			WHERE source_ip = ? AND display_id IS NULL AND client_id <> ?`, ip, req.ClientID).Scan(&fromIP); err != nil {
			return err
		}
		if fromIP >= m.MaxPairingsPerIP {
			return httpx.E(http.StatusTooManyRequests, "pairing_busy", "too many pairing requests from this address")
		}
		var pin string
		err := tx.QueryRowContext(r.Context(), `SELECT pin FROM web_display_pairings
			WHERE client_id = ? AND display_id IS NULL ORDER BY created_at DESC LIMIT 1`, req.ClientID).Scan(&pin)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if _, err := tx.ExecContext(r.Context(), `DELETE FROM web_display_pairings WHERE client_id = ? AND display_id IS NULL`, req.ClientID); err != nil {
			return err
		}
		var open int
		if err := tx.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM web_display_pairings WHERE display_id IS NULL`).Scan(&open); err != nil {
			return err
		}
		if evict := open - m.MaxOpenPairings + 1; evict > 0 {
			if _, err := tx.ExecContext(r.Context(), `DELETE FROM web_display_pairings WHERE id IN (
				SELECT id FROM web_display_pairings WHERE display_id IS NULL ORDER BY created_at, id LIMIT ?)`, evict); err != nil {
				return err
			}
		}
		if pin == "" {
			for i := 0; i < 100 && pin == ""; i++ {
				cand := randomPIN()
				var taken int
				if err := tx.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM web_display_pairings WHERE pin = ? AND display_id IS NULL`, cand).Scan(&taken); err != nil {
					return err
				}
				if taken == 0 {
					if err := tx.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM pairing_requests WHERE pin = ? AND device_id IS NULL AND expires_at > ?`, cand, ts(now)).Scan(&taken); err != nil {
						return err
					}
				}
				if taken == 0 {
					pin = cand
				}
			}
			if pin == "" {
				return httpx.E(http.StatusTooManyRequests, "pairing_busy", "no free PIN available")
			}
		}
		resp.PIN = pin
		_, err = tx.ExecContext(r.Context(), `INSERT INTO web_display_pairings(id, pin, client_id, user_agent, secret_hash, source_ip, created_at, expires_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, resp.PairingID, pin, req.ClientID, ua, hashToken(secret), ip, ts(now), resp.ExpiresAt)
		return err
	})
	if err != nil {
		return err
	}
	m.app.Bus.Publish(core.Event{Topic: core.TopicDevices, Kind: devices.EvPairing, Data: map[string]any{"pairingId": resp.PairingID, "kind": "web_display"}})
	return httpx.OK(w, resp)
}

// pairStatus handles GET /api/v1/display/pair/status?id=&secret=.
// The plaintext display token is delivered exactly once (cleared in the same transaction).
func (m *Module) pairStatus(w http.ResponseWriter, r *http.Request) error {
	id := r.URL.Query().Get("id")
	secret := r.URL.Query().Get("secret")
	if id == "" || secret == "" || len(id) > 64 || len(secret) > 256 {
		return httpx.ErrBadRequest
	}
	var out pairStatusResp
	read := func(q interface {
		QueryRowContext(context.Context, string, ...any) *sql.Row
	}) (sql.NullString, error) {
		var secretHash, expires, displayID string
		var token sql.NullString
		err := q.QueryRowContext(r.Context(), `SELECT secret_hash, expires_at, COALESCE(display_id, ''), token
			FROM web_display_pairings WHERE id = ?`, id).Scan(&secretHash, &expires, &displayID, &token)
		if errors.Is(err, sql.ErrNoRows) {
			out = pairStatusResp{State: "expired"}
			return token, nil
		}
		if err != nil {
			return token, err
		}
		if subtle.ConstantTimeCompare([]byte(hashToken(secret)), []byte(secretHash)) != 1 {
			return token, httpx.E(http.StatusForbidden, "pairing_secret_invalid", "invalid pairing secret")
		}
		switch exp, ok := parseTS(expires); {
		case displayID != "":
			out = pairStatusResp{State: "claimed", DisplayID: displayID}
		case !ok || !time.Now().Before(exp):
			out = pairStatusResp{State: "expired"}
		default:
			out = pairStatusResp{State: "pending"}
		}
		return token, nil
	}
	token, err := read(m.app.DB.R)
	if err != nil {
		return err
	}
	if out.State == "claimed" && token.Valid && token.String != "" {
		err = m.app.DB.Tx(r.Context(), func(tx *sql.Tx) error {
			tok, err := read(tx)
			if err != nil || out.State != "claimed" || !tok.Valid || tok.String == "" {
				return err
			}
			res, err := tx.ExecContext(r.Context(), `UPDATE web_display_pairings SET token = NULL WHERE id = ? AND token IS NOT NULL`, id)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 1 {
				out.Token = tok.String
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return httpx.OK(w, out)
}

// ---------------------------------------------------------------- devices.ExtraPairingProvider

// PairingPINsTaken reports whether pin is currently held by an open web display pairing.
func (m *Module) PairingPINsTaken(ctx context.Context, tx *sql.Tx, pin string, now time.Time) (bool, error) {
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM web_display_pairings WHERE pin = ? AND display_id IS NULL AND expires_at > ?`, pin, ts(now)).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}

// ListExtraPairings returns pending browser pairing requests for GET /api/v1/devices/pairing.
func (m *Module) ListExtraPairings(ctx context.Context, now time.Time) ([]devices.PairingView, error) {
	rows, err := m.app.DB.R.QueryContext(ctx, `SELECT id, pin, client_id, user_agent, source_ip, created_at, expires_at
		FROM web_display_pairings
		WHERE display_id IS NULL AND dismissed_at IS NULL AND expires_at > ?
		ORDER BY created_at DESC LIMIT 500`, ts(now))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []devices.PairingView{}
	for rows.Next() {
		var v devices.PairingView
		var ua, ip string
		if err := rows.Scan(&v.ID, &v.PIN, &v.HardwareID, &ua, &ip, &v.CreatedAt, &v.ExpiresAt); err != nil {
			return nil, err
		}
		v.Kind = "web_display"
		v.Hostname = shortBrowserLabel(ua)
		v.OS = "browser"
		v.VersionMatch = true
		if ip != "" {
			v.IPs = []string{ip}
		} else {
			v.IPs = []string{}
		}
		if t, ok := parseTS(v.CreatedAt); ok {
			v.AgeSeconds = int64(now.Sub(t).Seconds())
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// DismissExtraPairing hides a pending browser pairing from the unified list.
func (m *Module) DismissExtraPairing(ctx context.Context, r *http.Request, p *core.Principal, id string) (bool, error) {
	found := false
	err := m.app.DB.Tx(ctx, func(tx *sql.Tx) error {
		var ua string
		if err := tx.QueryRowContext(ctx, `SELECT user_agent FROM web_display_pairings WHERE id = ? AND display_id IS NULL`, id).Scan(&ua); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return err
		}
		found = true
		if _, err := tx.ExecContext(ctx, `UPDATE web_display_pairings SET dismissed_at = ? WHERE id = ?`, ts(time.Now()), id); err != nil {
			return err
		}
		return core.Audit(ctx, tx, p, clientIP(r), core.AuditEntry{
			Action: "web_display.pairing_dismissed", ObjectType: "web_display_pairing", ObjectID: id, ObjectName: shortBrowserLabel(ua),
		})
	})
	if err != nil || !found {
		return false, err
	}
	m.app.Bus.Publish(core.Event{Topic: core.TopicDevices, Kind: devices.EvPairing, Data: map[string]any{"pairingId": id, "dismissed": true, "kind": "web_display"}})
	return true, nil
}

// ClaimExtraPairing auto-claims a web display when the 6-digit PIN matches web_display_pairings.
func (m *Module) ClaimExtraPairing(ctx context.Context, tx *sql.Tx, r *http.Request, p *core.Principal, pin, name, zoneID, scaleMode string, now time.Time) (any, func(), bool, error) {
	var pairID, clientID, ua string
	err := tx.QueryRowContext(ctx, `SELECT id, client_id, user_agent FROM web_display_pairings
		WHERE pin = ? AND display_id IS NULL AND expires_at > ? ORDER BY created_at DESC LIMIT 1`, pin, ts(now)).Scan(&pairID, &clientID, &ua)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, false, nil
	}
	if err != nil {
		return nil, nil, false, err
	}
	if zoneID != "" {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM zones WHERE id = ?`, zoneID).Scan(&n); err != nil {
			return nil, nil, false, err
		}
		if n == 0 {
			return nil, nil, false, httpx.Invalid("zoneId", "unknown_zone")
		}
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = shortBrowserLabel(ua)
	}
	if utf8.RuneCountInString(name) > 100 || !printable(name, 400) {
		return nil, nil, false, httpx.Invalid("name", "invalid")
	}
	if !validScaleMode(scaleMode) {
		scaleMode = "contain"
	}
	displayID := ids.New()
	token := ids.Token(32)
	pos := 1
	if zoneID != "" {
		if np, err := modkit.NextPosition(ctx, tx, zoneID, "", ""); err == nil && np > 0 {
			pos = np
		}
	}
	nowStr := ts(now)
	if _, err := tx.ExecContext(ctx, `INSERT INTO web_displays(id, name, zone_id, group_id, position, scale_mode, rotation, blackout, token_hash, created_at, updated_at)
		VALUES (?, ?, NULLIF(?, ''), NULL, ?, ?, 0, 0, ?, ?, ?)`,
		displayID, name, zoneID, pos, scaleMode, hashToken(token), nowStr, nowStr); err != nil {
		return nil, nil, false, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE web_display_pairings SET display_id = ?, token = ?, expires_at = ? WHERE id = ?`,
		displayID, token, ts(now.Add(pairingMaxAge)), pairID); err != nil {
		return nil, nil, false, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM web_display_pairings WHERE client_id = ? AND id <> ?`, clientID, pairID); err != nil {
		return nil, nil, false, err
	}
	if err := core.Audit(ctx, tx, p, clientIP(r), core.AuditEntry{
		Action: "web_display.claimed", ObjectType: "web_display", ObjectID: displayID, ObjectName: name, ZoneID: zoneID,
		New: map[string]any{"name": name, "zoneId": zoneID, "scaleMode": scaleMode},
	}); err != nil {
		return nil, nil, false, err
	}
	row := &Row{
		ID: displayID, Name: name, ZoneID: zoneID, Position: pos,
		ScaleMode: scaleMode, Rotation: 0, Blackout: false,
		CreatedAt: nowStr, UpdatedAt: nowStr,
	}
	view := m.toView(row)
	after := func() {
		m.app.Bus.Publish(core.Event{Topic: core.TopicDevices, Kind: devices.EvClaimed, ID: displayID, ZoneID: zoneID, Data: map[string]any{"kind": "web_display"}})
	}
	return map[string]any{"kind": "web_display", "webDisplay": view}, after, true, nil
}

func shortBrowserLabel(ua string) string {
	l := strings.ToLower(ua)
	switch {
	case strings.Contains(l, "tizen"):
		return "Samsung TV"
	case strings.Contains(l, "web0s") || strings.Contains(l, "webos"):
		return "LG TV"
	case strings.Contains(l, "aft"):
		return "Fire TV"
	case strings.Contains(l, "crkey"):
		return "Chromecast"
	case strings.Contains(l, "ipad"):
		return "iPad"
	case strings.Contains(l, "iphone"):
		return "iPhone"
	case strings.Contains(l, "android"):
		return "Android Screen"
	case strings.Contains(l, "edg/"):
		return "Edge Browser"
	case strings.Contains(l, "firefox"):
		return "Firefox Browser"
	case strings.Contains(l, "chrome"):
		return "Chrome Browser"
	case strings.Contains(l, "safari"):
		return "Safari Browser"
	default:
		return "Web Display"
	}
}
